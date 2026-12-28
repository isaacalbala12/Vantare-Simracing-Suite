"""PostgreSQL local y desechable para el informe con su registro; sin Docker.

Aplica toda la cadena de migraciones, comprueba que sin la nueva el sobre conjunto
se rechaza y prueba la nueva y su vuelta atrás. Nunca acepta una conexión.
"""
import argparse
import os
import pathlib
import socket
import subprocess
import tempfile

import commercial_report_text
import commercial_text_retention as retention
from commercial_report_with_log import STEM, run_report_with_log
from commercial_unclaimed_purchases import catalog

parser = argparse.ArgumentParser()
parser.add_argument('--pg-bin', required=True)
parser.add_argument('--output', required=True)
args = parser.parse_args()
ROOT = pathlib.Path(__file__).resolve().parents[2]
OUT = pathlib.Path(args.output).resolve()
OUT.mkdir(parents=True, exist_ok=True)
BIN = pathlib.Path(args.pg_bin).resolve()
ENV = {k: v for k, v in os.environ.items() if not k.startswith(('PG', 'POLAR', 'SUPABASE'))}
ENV.update(PGCLIENTENCODING='UTF8', LC_ALL='C', LANG='C')
FUNCTION = 'f private.testing_report_v2_submit(uuid,jsonb)'


def run(prog, *parameters):
    result = subprocess.run([str(BIN / prog), *map(str, parameters)], env=ENV,
                            capture_output=True, text=True, encoding='utf-8', errors='replace')
    if result.returncode:
        raise RuntimeError(result.stderr or result.stdout)
    return result.stdout


def apply(path):
    # El árbol de Windows puede traer CRLF, que cambiaría el texto de la función.
    copy = OUT / 'aplicar.sql'
    copy.write_text(path.read_text(encoding='utf-8'), encoding='utf-8', newline='\n')
    run('psql', *conn, '-f', copy)


with socket.socket() as probe:
    probe.bind(('127.0.0.1', 0))
    port = probe.getsockname()[1]
with tempfile.TemporaryDirectory(prefix='vantare-informe-') as tmp:
    data = pathlib.Path(tmp) / 'data'
    run('initdb', '-D', data, '-U', 'postgres', '--auth=trust', '--encoding=UTF8', '--no-locale')
    # pg_ctl deja al servidor con la salida heredada: sin tuberías que esperar.
    subprocess.run([str(BIN / 'pg_ctl'), '-D', str(data), '-l', str(OUT / 'postgres.log'), '-o',
        f'-h 127.0.0.1 -p {port} -c unix_socket_directories= -c fsync=off -c shared_buffers=64MB', '-w', 'start'],
        env=ENV, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    conn = ['-X', '-h', '127.0.0.1', '-p', str(port), '-U', 'postgres', '-d', 'postgres',
            '-v', 'ON_ERROR_STOP=1', '-v', 'VERBOSITY=verbose', '-At']
    try:
        # El mismo arranque que el arnés comercial, sin pgTAP.
        hardening = (ROOT / 'supabase/tests/run-supabase-hardening-postgres.ps1').read_text(encoding='utf-8')
        bootstrap = hardening.split("Write-Utf8NoBom $bootstrap @'", 1)[1].split("'@", 1)[0]
        harness = (ROOT / 'supabase/tests/run-commercial-local.py').read_text(encoding='utf-8')
        bootstrap = bootstrap.replace('create extension if not exists pgtap;', '')
        bootstrap += '\nalter default privileges in schema public grant all on tables to service_role;\n'
        bootstrap += harness.split('bootstrap += """', 1)[1].split('"""', 1)[0]
        (OUT / 'bootstrap.sql').write_text(bootstrap, encoding='utf-8')
        run('psql', *conn, '-c', "alter database postgres set timezone='UTC'")
        run('psql', *conn, '-f', OUT / 'bootstrap.sql')
        previous = [p for p in sorted((ROOT / 'supabase/migrations').glob('*.sql')) if p.stem < STEM]
        for path in previous:
            try:
                apply(path)
            except RuntimeError as error:
                raise RuntimeError(f'{path.name}: {error}') from error
        print(f'{len(previous)} migraciones previas', flush=True)
        up = ROOT / 'supabase/migrations' / (STEM + '.sql')
        down = ROOT / 'supabase/rollbacks' / (STEM + '.down.sql')
        run_report_with_log(BIN, conn, ENV, run, migrated=False)
        before = catalog(run, conn)
        apply(up)
        after = catalog(run, conn)
        assert {k for k in before.keys() | after.keys() if before.get(k) != after.get(k)} == {FUNCTION}
        print('PASS solo cambia', FUNCTION, flush=True)
        run_report_with_log(BIN, conn, ENV, run)
        kept = "select count(*) from public.testing_report_followup where report_metadata ? 'kind'"
        count = run('psql', *conn, '-c', kept)
        apply(down)
        assert catalog(run, conn) == before, 'la vuelta atrás no deja la base como estaba'
        assert run('psql', *conn, '-c', kept) == count and int(count) > 0
        print('PASS vuelta atrás exacta, con los informes conservados', flush=True)
        run_report_with_log(BIN, conn, ENV, run, migrated=False)
        apply(up)
        assert catalog(run, conn) == after
        print('PASS reaplicada', flush=True)

        # Encima, el texto del tester.
        text = commercial_report_text
        up = ROOT / 'supabase/migrations' / (text.STEM + '.sql')
        down = ROOT / 'supabase/rollbacks' / (text.STEM + '.down.sql')
        text.run_report_text(BIN, conn, ENV, run, migrated=False)
        apply(up)
        changed = catalog(run, conn)
        assert {k for k in after if after[k] != changed.get(k)} == {'r testing_contributions'} and after.keys() == changed.keys()
        text.run_report_text(BIN, conn, ENV, run)
        apply(down)
        assert catalog(run, conn) == after, 'la vuelta atrás no deja la base como estaba'
        text.run_report_text(BIN, conn, ENV, run, migrated=False)
        apply(up)
        print('PASS texto: vuelta atrás exacta y reaplicada', flush=True)

        # Y su borrado a los 90 días.
        previous_catalog = catalog(run, conn)
        up = ROOT / 'supabase/migrations' / (retention.STEM + '.sql')
        down = ROOT / 'supabase/rollbacks' / (retention.STEM + '.down.sql')
        retention.run_text_retention(conn, run, migrated=False)
        apply(up)
        purging = catalog(run, conn)
        purge = 'f private.testing_contribution_purge_evidence()'
        assert {k for k in previous_catalog.keys() | purging.keys()
                if previous_catalog.get(k) != purging.get(k)} == {purge}
        retention.run_text_retention(conn, run)
        apply(down)
        assert catalog(run, conn) == previous_catalog, 'la vuelta atrás no deja la base como estaba'
        retention.run_text_retention(conn, run, migrated=False)
        apply(up)
        assert catalog(run, conn) == purging
        print('PASS borrado del texto: vuelta atrás exacta y reaplicada', flush=True)

        # Y el plazo de los que nadie decide.
        up = ROOT / 'supabase/migrations' / (retention.STEM_180 + '.sql')
        down = ROOT / 'supabase/rollbacks' / (retention.STEM_180 + '.down.sql')
        retention.run_undecided_retention(conn, run, migrated=False)
        apply(up)
        undecided = catalog(run, conn)
        assert {k for k in purging.keys() | undecided.keys() if purging.get(k) != undecided.get(k)} == {purge}
        retention.run_undecided_retention(conn, run)
        retention.run_text_retention(conn, run)
        apply(down)
        assert catalog(run, conn) == purging, 'la vuelta atrás no deja la base como estaba'
        retention.run_undecided_retention(conn, run, migrated=False)
        apply(up)
        assert catalog(run, conn) == undecided
        print('PASS 180 días sin decidir: vuelta atrás exacta y reaplicada', flush=True)
    finally:
        subprocess.run([str(BIN / 'pg_ctl'), '-D', str(data), '-m', 'immediate', '-w', 'stop'], env=ENV,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
