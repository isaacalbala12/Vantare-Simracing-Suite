"""PostgreSQL local y desechable para #1506; sirve en Windows sin Docker.

--base produccion: lo aplicado hoy en producción (98 hasta 20261024182517 más
20261226010000). --base completa: toda la cadena. Nunca acepta una conexión.
"""
import argparse
import os
import pathlib
import socket
import subprocess
import tempfile

from commercial_unclaimed_purchases import STEMS, assert_only_new, assert_only_unclaimed, catalog, run_unclaimed_purchases

parser = argparse.ArgumentParser()
parser.add_argument('--pg-bin', required=True)
parser.add_argument('--base', choices=['produccion', 'completa'], required=True)
parser.add_argument('--output', required=True)
parser.add_argument('--deno-bin', help='Además, el recorrido entero con las funciones Edge reales')
args = parser.parse_args()
ROOT = pathlib.Path(__file__).resolve().parents[2]
OUT = pathlib.Path(args.output).resolve()
OUT.mkdir(parents=True, exist_ok=True)
BIN = pathlib.Path(args.pg_bin).resolve()
ENV = {k: v for k, v in os.environ.items() if not k.startswith(('PG', 'POLAR', 'SUPABASE'))}
ENV.update(PGCLIENTENCODING='UTF8', LC_ALL='C', LANG='C')


def run(prog, *parameters):
    result = subprocess.run([str(BIN / prog), *map(str, parameters)], env=ENV,
                            capture_output=True, text=True, encoding='utf-8', errors='replace')
    if result.returncode:
        raise RuntimeError(result.stderr or result.stdout)
    return result.stdout


def start(data, port):
    # pg_ctl deja al servidor con la salida heredada: sin tuberías que esperar.
    subprocess.run([str(BIN / 'pg_ctl'), '-D', str(data), '-l', str(OUT / 'postgres.log'), '-o',
        f'-h 127.0.0.1 -p {port} -c unix_socket_directories= -c fsync=off -c shared_buffers=64MB', '-w', 'start'],
        env=ENV, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


with socket.socket() as probe:
    probe.bind(('127.0.0.1', 0))
    port = probe.getsockname()[1]
with tempfile.TemporaryDirectory(prefix='vantare-1506-') as tmp:
    data = pathlib.Path(tmp) / 'data'
    run('initdb', '-D', data, '-U', 'postgres', '--auth=trust', '--encoding=UTF8', '--no-locale')
    start(data, port)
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
        applied = 0
        for path in sorted((ROOT / 'supabase/migrations').glob('*.sql')):
            version = path.name[:14]
            if path.stem in STEMS or (args.base == 'produccion' and
                    '20261024182517' < version != '20261226010000'):
                continue
            try:
                run('psql', *conn, '-f', path)
            except RuntimeError as error:
                raise RuntimeError(f'{path.name}: {error}') from error
            applied += 1
        assert args.base == 'completa' or applied == 99, applied
        print(f'base {args.base}: {applied} migraciones previas', flush=True)
        down = {stem: ROOT / 'supabase/rollbacks' / (stem + '.down.sql') for stem in STEMS}
        for stem in STEMS:
            up = ROOT / 'supabase/migrations' / (stem + '.sql')
            before = catalog(run, conn)
            run('psql', *conn, '-f', up)
            # La última cambia objetos, pero solo de este circuito.
            check = assert_only_unclaimed if stem == STEMS[-1] else assert_only_new
            print(stem, 'objetos:', len(check(before, catalog(run, conn))), flush=True)
            run('psql', *conn, '-f', down[stem])
            assert catalog(run, conn) == before, 'la vuelta atrás no deja la base como estaba'
            run('psql', *conn, '-f', up)
            print('vuelta atrás exacta y reaplicada', flush=True)
        # Cada recorrido, en su copia de la base, a la vez que las comprobaciones.
        journeys = []
        for name in ('purchases', 'refunds', 'mails') if args.deno_bin else ():
            run('psql', *conn, '-d', 'template1', '-c', f'create database e2e_{name} template postgres')
            run('psql', *conn, '-d', 'template1', '-c', f"alter database e2e_{name} set timezone='UTC'")
        for name in ('purchases', 'refunds', 'mails') if args.deno_bin else ():
            log = OUT / f'e2e-{name}.log'
            with log.open('wb') as output:
                journeys.append((log, subprocess.Popen([args.deno_bin, 'test', '--frozen', '--allow-read', '--allow-env',
                    '--allow-run=' + str(BIN / 'psql.exe' if os.name == 'nt' else BIN / 'psql'),
                    '--config', str(ROOT / 'supabase/tests/license-e2e-deno.json'),
                    str(ROOT / f'supabase/tests/unclaimed-{name}-e2e.ts')],
                    env={**ENV, 'UNCLAIMED_PSQL': str(BIN / ('psql.exe' if os.name == 'nt' else 'psql')),
                         'UNCLAIMED_PORT': str(port), 'UNCLAIMED_DB': f'e2e_{name}', 'NO_COLOR': '1'},
                    stdout=output, stderr=subprocess.STDOUT)))
        try:
            run_unclaimed_purchases(BIN, conn, ENV, run, OUT)
        finally:
            codes = [process.wait() for _, process in journeys]
        for log, _ in journeys:
            print(log.read_text(encoding='utf-8', errors='replace')[-6000:], flush=True)
        if any(codes):
            raise SystemExit(1)
        # Con compras apuntadas, la vuelta atrás conserva el rastro.
        for stem in reversed(STEMS):
            run('psql', *conn, '-f', down[stem])
        assert run('psql', *conn, '-c', "select (select count(*)>0 from private.billing_unclaimed_purchases)"
                   " and (select count(*)>0 from private.billing_unclaimed_refunds)"
                   " and (select count(*)>0 from private.billing_unclaimed_mails)").strip() == 't'
        print('vuelta atrás con datos: conserva las compras', flush=True)
    finally:
        subprocess.run([str(BIN / 'pg_ctl'), '-D', str(data), '-m', 'immediate', '-w', 'stop'], env=ENV,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
