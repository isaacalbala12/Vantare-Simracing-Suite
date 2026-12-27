"""El texto del tester: se guarda tal cual, lo lee el dueño, no el clasificador, y se borra con la cuenta.

Lo llaman run-commercial-local.py (CI) y run-report-with-log-local.py.
Nunca recibe una conexión de fuera.
"""
import json
import uuid

from commercial_report_with_log import changed, combined

STEM = '20261227060000_texto_del_tester'
ISSUER = 'https://report-text.clerk.invalid'
MARK = 'TEXTO-DEL-TESTER'
TITLE = MARK + ' <b>no arranca</b>'
BODY = MARK + ' <script>alert(1)</script>\nhttps://ejemplo.invalid ñ 🏁'


def run_report_text(bin_path, conn, env, run, migrated=True, admin=None):
    """admin: conexión que puede tomar el papel del clasificador, si conn no puede."""
    def sql(statement, role=None):
        target = admin or conn if role == 'vantare_triage' else conn
        return run('psql', *target, '-q', '-c', (f'set role {role}; ' if role else '') + statement).strip()

    def denied(statement, role=None):
        try:
            sql(statement, role)
        except RuntimeError as error:
            # También es 42501, pero no prueba nada: la consulta no llega a hacerse.
            assert 'to set role' not in str(error), str(error)
            return next(code for code in ('42501', '22023', '23514') if code in str(error))
        return None

    def same(actual, expected, name):
        assert actual == expected, f'{name}: {actual!r} != {expected!r}'
        print('PASS', name, flush=True)

    def submit(body):
        return ("select row_to_json(r) from public.testing_report_v2_submit_admitted("
                f"'{account}',$cuerpo${json.dumps(body)}$cuerpo$::jsonb) r")

    def columns_with_text():
        """Todas las tablas propias donde aparece el texto, sea cual sea la columna."""
        return sql(f"""create temp table halladas(t text);
do $b$ declare r record; n bigint; begin
 for r in select c.oid::regclass t from pg_class c join pg_namespace n on n.oid=c.relnamespace
  where n.nspname in ('public','private','pilot_private') and c.relkind='r' loop
  execute format('select count(*) from %s x where x::text like %L',r.t,'%{MARK}%') into n;
  if n>0 then insert into halladas values(r.t::text); end if;
 end loop; end $b$;
select coalesce(string_agg(t,',' order by t),'') from halladas""")

    for field in ('title', 'body'):
        same(denied(f'select {field} from public.testing_contributions limit 0', 'vantare_triage'),
             '42501' if migrated else None, f"el clasificador {'no ' if migrated else ''}lee {field}")
    if not migrated:
        return

    account, other = str(uuid.uuid4()), str(uuid.uuid4())
    sql(f"insert into private.clerk_issuers(issuer,authorized_parties,enabled) values('{ISSUER}',array['fixture'],true)")
    for value in (account, other):
        sql(f"""insert into public.profiles(id,email) values('{value}','{value}@example.invalid');
insert into public.account_identities(issuer,subject,account_id,user_event_at)
 values('{ISSUER}','user_{value.replace('-', '')}','{value}','2026-12-01');
insert into public.testing_center_memberships(user_id,actor_id,role) values('{value}','fixture-{value}','tester');""")

    body = combined() | {'title': TITLE, 'body': BODY}
    same(json.loads(sql(submit(body), 'service_role'))['report_state'], 'received', 'informe con texto y registro')
    plain = changed(combined() | {'title': TITLE, 'body': BODY}, variant='diagnostic',
                    context=body['report'], attachments=None, report=None)
    same(json.loads(sql(submit(plain), 'service_role'))['report_state'], 'received', 'informe con texto, sin registro')
    for sent in (body, plain):
        row = json.loads(sql("select json_build_object('title',title,'body',body) from public.testing_contributions "
                             f"where id='{sent['report_id']}'"))
        same(row, {'title': TITLE, 'body': BODY}, 'guardado tal cual')
        item = json.loads(sql(f"select item from private.native_admin_reports('{ISSUER}') "
                              f"where item->>'report_id'='{sent['report_id']}'"))
        same((item['title'], item['action_text']), (TITLE, BODY), 'la lista del dueño lo trae')
    for change in ({'title': 'a' * 121}, {'body': 'a' * 1001}, {'body': '  '}):
        assert denied(submit(combined() | change), 'service_role') in ('22023', '23514'), change
    print('PASS fuera de límites no se guarda', flush=True)
    same(columns_with_text(), 'testing_contributions', 'el texto está en una sola tabla')
    same(sql("select count(id) from public.testing_contributions where state='received'", 'vantare_triage') > '0',
         True, 'el clasificador sigue viendo la cola')

    def erase(value):
        return sql("select public.apply_clerk_user_event("
                   f"'evt_{value.replace('-', '')}',repeat('a',64),'{ISSUER}',"
                   f"'user_{value.replace('-', '')}','user.deleted','2026-12-02T00:00:00Z',null)", 'service_role')
    same(erase(other), 'applied', 'se borra otra cuenta')
    same(columns_with_text(), 'testing_contributions', 'y el texto de esta sigue')
    same(erase(account), 'applied', 'se borra la cuenta del tester')
    same(columns_with_text(), '', 'y no queda su texto en ninguna tabla')
