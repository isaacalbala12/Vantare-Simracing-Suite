"""Un informe y su registro en un solo envío: casos reales, solo en bases desechables.

Lo llaman run-commercial-local.py (CI) y run-report-with-log-local.py.
Nunca recibe una conexión de fuera.
"""
import copy
import hashlib
import json
import re
import subprocess
import uuid
from concurrent.futures import ThreadPoolExecutor

STEM = '20261227020000_informe_con_registro'
PRIVATE = '[contenido retirado por privacidad]'
LOG = '[{"level":"ERROR","module":"services","relative_ms":100}]'
REPORT = {'app_version': '1.2.3', 'os_family': 'windows', 'os_version': 'Windows 10.0.1',
          'module': 'hub', 'kind': 'bug'}


def combined():
    identifier = str(uuid.uuid4())
    return {
        'contract_version': 'testing.report.v2', 'report_id': identifier, 'channel': 'testers',
        'title': PRIVATE, 'body': PRIVATE, 'consent': True, 'variant': 'triage',
        'idempotency_key': 'draft_' + hashlib.sha256(identifier.encode()).hexdigest(),
        'context': {'app_version': '1.2.3', 'app_channel': 'testers', 'game': 'none', 'game_version': None,
                    'system': {}, 'telemetry_summary': None, 'posthog_session_id': None,
                    'consent': {'version': 'triage-v2', 'items': ['app_log'], 'accepted_at': '2026-11-03T12:00:00Z'}},
        'attachments': [{'kind': 'app_log', 'content': LOG, 'sha256': hashlib.sha256(LOG.encode()).hexdigest()}],
        'report': dict(REPORT),
    }


def changed(body, **fields):
    out = copy.deepcopy(body)
    for name, value in fields.items():
        if value is None:
            del out[name]
        else:
            out[name] = value
    return out


def run_report_with_log(bin_path, conn, env, run, migrated=True):
    def sql(statement):
        return run('psql', *conn, '-q', '-c', statement).strip()

    def submit(account, body):
        """El recibo, o el código SQL del rechazo."""
        statement = ("set role service_role; select row_to_json(r) from public.testing_report_v2_submit_admitted("
                     f"'{account}',$cuerpo${json.dumps(body)}$cuerpo$::jsonb) r")
        result = subprocess.run([str(bin_path / 'psql'), *map(str, conn), '-q', '-c', statement], env=env,
                                capture_output=True, text=True, encoding='utf-8', errors='replace')
        if result.returncode:
            return re.search(r'ERROR:\s+(\w{5}):', result.stderr)[1]
        rows = result.stdout.strip().splitlines()
        assert len(rows) == 1, rows
        return json.loads(rows[0])

    def stored(body):
        return json.loads(sql(f"""select json_build_object(
          'raiz',(select count(*) from public.testing_contributions where id='{body['report_id']}'),
          'contexto',(select count(*) from public.testing_contribution_context where contribution_id='{body['report_id']}'),
          'adjuntos',(select count(*) from public.testing_contribution_attachments where contribution_id='{body['report_id']}'),
          'claves',(select count(*) from private.testing_report_v2_keys where report_id='{body['report_id']}'),
          'datos',(select report_metadata from public.testing_report_followup where contribution_id='{body['report_id']}'))"""))

    def same(actual, expected, name):
        assert actual == expected, f'{name}: {actual!r} != {expected!r}'
        print('PASS', name, flush=True)

    nothing = {'raiz': 0, 'contexto': 0, 'adjuntos': 0, 'claves': 0, 'datos': None}
    everything = {'raiz': 1, 'contexto': 1, 'adjuntos': 1, 'claves': 1, 'datos': REPORT}
    account = str(uuid.uuid4())
    sql(f"""insert into public.profiles(id,email) values('{account}','{account}@example.invalid');
insert into public.testing_center_memberships(user_id,actor_id,role) values('{account}','fixture-{account}','tester');""")

    body = combined()
    if not migrated:
        same(submit(account, body), '22023', 'sin la migración el sobre conjunto se rechaza')
        same(stored(body), nothing, 'y no deja nada')
        return
    first = submit(account, body)
    same((first['report_id'], first['report_state'], first['idempotent']), (body['report_id'], 'received', False),
         'un envío, un recibo')
    same(stored(body), everything, 'informe y registro bajo la misma raíz')
    again = submit(account, body)
    same((again['idempotent'], again['created_at']), (True, first['created_at']), 'reintentar da el mismo recibo')
    same(stored(body), everything, 'y no duplica')
    same(submit(account, changed(body, report={**REPORT, 'module': 'launcher'})), '23505', 'misma clave con otros datos')

    race = combined()
    with ThreadPoolExecutor(4) as pool:
        receipts = list(pool.map(lambda _: submit(account, race), range(4)))
    same(sorted(r['idempotent'] for r in receipts), [False, True, True, True], 'cuatro a la vez: uno solo crea')
    same(stored(race), everything, 'carrera sin duplicados')

    for name, change in {
        'huella del registro falsa': {'attachments': [{'kind': 'app_log', 'content': LOG, 'sha256': '0' * 64}]},
        'dato desconocido': {'report': {**REPORT, 'note': 'prosa'}},
        'tipo desconocido': {'report': {**REPORT, 'kind': 'prosa'}},
        'dato que no es texto': {'report': {**REPORT, 'module': 7}},
        'datos que no son objeto': {'report': []},
        'datos sin registro': {'variant': 'simple', 'context': None, 'attachments': None},
    }.items():
        bad = changed(combined(), **change)
        code = submit(account, bad)
        assert code in ('22023', '23514'), (name, code)
        same(stored(bad), nothing, f'{name}: rechazado entero')

    old = changed(combined(), report=None)
    same(submit(account, old)['report_state'], 'received', 'cliente anterior: solo el registro')
    same(stored(old), {**everything, 'datos': None}, 'se guarda como antes')
    for data in ({k: v for k, v in REPORT.items() if k != 'kind'}, REPORT):
        diagnostic = changed(combined(), variant='diagnostic', context=data, attachments=None, report=None)
        same(submit(account, diagnostic)['report_state'], 'received', f"solo el informe, {'con' if 'kind' in data else 'sin'} tipo")
        same(stored(diagnostic)['datos'], data, 'con sus datos')

    # Una plaza por sobre: el reintento no gasta otra.
    other = str(uuid.uuid4())
    sql(f"insert into public.profiles(id,email) values('{other}','{other}@example.invalid')")
    week = "date_trunc('week',clock_timestamp() at time zone 'UTC')::date"

    def admit(index):
        return sql(f"select public.testing_report_admit_account('{other}','draft_{index}',repeat('a',64),{week})")
    same([admit(0), admit(0), *(admit(i) for i in range(1, 6))], ['t'] * 6 + ['f'],
         'cinco sobres al día; el reintento no cuenta')
