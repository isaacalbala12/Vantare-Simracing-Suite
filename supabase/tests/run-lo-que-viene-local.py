"""PostgreSQL local y desechable: el publicador de «Lo que viene» de 40 líneas a 9.

Aplica lo que hay hoy en producción (hasta 20261024182517 más 20261226010000) y usa
el guion real contra un LOGIN real del rol publicador. Nunca acepta una conexión.
"""
import argparse
import http.server
import json
import os
import pathlib
import socket
import subprocess
import sys
import tempfile
import threading

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--pg-bin', required=True)
parser.add_argument('--output', required=True)
args = parser.parse_args()
ROOT = pathlib.Path(__file__).resolve().parents[2]
OUT = pathlib.Path(args.output).resolve()
OUT.mkdir(parents=True, exist_ok=True)
BIN = pathlib.Path(args.pg_bin).resolve()
ENV = {k: v for k, v in os.environ.items() if not k.startswith(('PG', 'POLAR', 'SUPABASE', 'VANTARE_SUPABASE'))}
ENV.update(PGCLIENTENCODING='UTF8', LC_ALL='C', LANG='C', PYTHONDONTWRITEBYTECODE='1', PYTHONIOENCODING='utf-8')


def run(prog, *parameters):
    result = subprocess.run([str(BIN / prog), *map(str, parameters)], env=ENV,
                            capture_output=True, text=True, encoding='utf-8', errors='replace')
    if result.returncode:
        raise RuntimeError(result.stderr or result.stdout)
    return result.stdout.strip()


with socket.socket() as probe:
    probe.bind(('127.0.0.1', 0))
    port = probe.getsockname()[1]
with tempfile.TemporaryDirectory(prefix='vantare-lqv-') as tmp:
    data = pathlib.Path(tmp) / 'data'
    run('initdb', '-D', data, '-U', 'postgres', '--auth=trust', '--encoding=UTF8', '--no-locale')
    subprocess.run([str(BIN / 'pg_ctl'), '-D', str(data), '-l', str(OUT / 'postgres.log'), '-o',
                    f'-h 127.0.0.1 -p {port} -c unix_socket_directories= -c fsync=off', '-w', 'start'],
                   env=ENV, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    conn = ['-X', '-h', '127.0.0.1', '-p', str(port), '-U', 'postgres', '-d', 'postgres',
            '-v', 'ON_ERROR_STOP=1', '-At', '-q']

    def sql(text):
        return run('psql', *conn, '-c', text)

    class Rest(http.server.BaseHTTPRequestHandler):
        """La lectura pública de PostgREST, servida desde la base desechable."""
        def do_POST(self):
            row = sql("select coalesce(json_agg(r),'[]') from public.visual_roadmap_current_v2() r")
            body = row.encode()
            self.send_response(200)
            self.send_header('Content-Length', str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *ignored):
            pass

    server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Rest)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        hardening = (ROOT / 'supabase/tests/run-supabase-hardening-postgres.ps1').read_text(encoding='utf-8')
        bootstrap = hardening.split("Write-Utf8NoBom $bootstrap @'", 1)[1].split("'@", 1)[0]
        harness = (ROOT / 'supabase/tests/run-commercial-local.py').read_text(encoding='utf-8')
        bootstrap = bootstrap.replace('create extension if not exists pgtap;', '')
        bootstrap += '\nalter default privileges in schema public grant all on tables to service_role;\n'
        bootstrap += harness.split('bootstrap += """', 1)[1].split('"""', 1)[0]
        (OUT / 'bootstrap.sql').write_text(bootstrap, encoding='utf-8')
        run('psql', *conn, '-f', OUT / 'bootstrap.sql')
        applied = 0
        for path in sorted((ROOT / 'supabase/migrations').glob('*.sql')):
            if '20261024182517' < path.name[:14] != '20261226010000':
                continue
            run('psql', *conn, '-f', path)
            applied += 1
        assert applied == 99, applied

        # Lo publicado hoy: 40 tareas con el texto «Estado: …».
        old = {'schemaVersion': 2, 'items': [
            {'id': f'550e8400-e29b-41d4-a716-{n:012x}', 'section': 'now', 'area': 'Hub',
             'title': {'es': f'Tarea {n}', 'en': '', 'pt': '', 'it': ''},
             'body': {'es': 'Estado: En curso', 'en': '', 'pt': '', 'it': ''},
             'version': None, 'dueDate': None} for n in range(1, 41)]}
        sql(f"select public.visual_roadmap_publish($d${json.dumps(old)}$d$::jsonb)")

        read = {'VANTARE_SUPABASE_URL': f'http://127.0.0.1:{server.server_port}', 'VANTARE_SUPABASE_ANON_KEY': 'local'}
        write = {'PGHOST': '127.0.0.1', 'PGPORT': str(port), 'PGDATABASE': 'postgres',
                 'PGUSER': 'vantare_roadmap_publisher', 'PSQL': str(BIN / 'psql')}

        def publisher(*options, expected=0, **extra):
            result = subprocess.run([sys.executable, str(ROOT / 'vantare-v2/scripts/publish_roadmap.py'), *options],
                                    env={**ENV, **read, **write, **extra}, capture_output=True, text=True, encoding='utf-8')
            print(f"\n$ publish_roadmap.py {' '.join(pathlib.Path(o).name for o in options)}  (salida {result.returncode})")
            print((result.stdout + result.stderr).strip())
            assert result.returncode == expected, result.returncode
            return result.stdout + result.stderr

        def state():
            found = sql("select (select count(*) from public.visual_roadmap), jsonb_array_length(document->'items'), id "
                        "from public.visual_roadmap where status='published'")
            total, items, current = found.split('|')
            return int(total), int(items), current

        before = state()
        assert before[:2] == (1, 40), before
        assert 'Retira 40 de 40' in publisher()
        assert state() == before, 'el ensayo ha escrito'
        assert 'no hay aprobación' in publisher('--publicar', expected=1)
        assert state() == before
        assert 'no es el rol' in publisher('--publicar', expected=1, PGUSER='postgres')
        approval = OUT / 'aprobacion.sql'
        publisher('--aprobacion', str(approval))
        assert state() == before
        run('psql', *conn, '-f', approval)
        out = publisher('--publicar')
        after = state()
        assert after[:2] == (2, 9) and after[2] in out, after
        assert sql('select count(*) from public.visual_roadmap_sync_approvals') == '0'
        assert sql("select document->'items'->3->'title'->>'es' from public.visual_roadmap_current_v2()") \
            == 'Análisis de tus vueltas'
        # La lectura de las apps instaladas (v1) sigue dando las 9.
        assert sql("select jsonb_array_length(document->'items') from public.visual_roadmap_current()") == '9'
        assert 'Sin cambios' in publisher()
        assert after[2] in publisher('--publicar')
        assert state() == after, 'repetir ha creado otra publicación'
        print('\nPASS: 99 migraciones; 40 → 9 con aprobación de un solo uso; repetir no crea otra publicación')
    finally:
        server.shutdown()
        subprocess.run([str(BIN / 'pg_ctl'), '-D', str(data), '-m', 'fast', '-w', 'stop'],
                       env=ENV, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
