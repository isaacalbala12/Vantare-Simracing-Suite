"""El texto del tester se borra a los 90 días de decidir el informe.

Lo llaman run-commercial-local.py (CI) y run-report-with-log-local.py.
Nunca recibe una conexión de fuera.
"""
import json
import uuid

from commercial_report_with_log import changed, combined

STEM = '20261228010000_texto_del_tester_90_dias'
GONE = 'Texto borrado a los 90 días'
ISSUER = 'https://report-retention.clerk.invalid'
PURGE = 'select private.testing_contribution_purge_evidence()'


def run_text_retention(conn, run, migrated=True):
    def sql(statement):
        return run('psql', *conn, '-q', '-c', statement).strip()

    def same(actual, expected, name):
        assert actual == expected, f'{name}: {actual!r} != {expected!r}'
        print('PASS', name, flush=True)

    def person(role=None):
        account = str(uuid.uuid4())
        subject = 'user_' + account.replace('-', '')
        sql(f"""insert into public.profiles(id,email) values('{account}','{account}@example.invalid');
insert into public.account_identities(issuer,subject,account_id,user_event_at)
 values('{ISSUER}','{subject}','{account}','2026-12-01');""")
        if role:
            sql(f"""insert into public.testing_center_memberships(user_id,actor_id,role)
 values('{account}','fixture-{account}','{role}')""")
        return account, subject

    def send(account, mark):
        body = combined() | {'title': f'{mark} título', 'body': f'{mark} lo que he escrito'}
        statement = ("set role service_role; select row_to_json(r) from public.testing_report_v2_submit_admitted("
                     f"'{account}',$cuerpo${json.dumps(body)}$cuerpo$::jsonb) r")
        return body, statement

    def decide(body, days, decision='declined'):
        report = body['report_id']
        sql(f"select private.testing_contribution_review_as('{owner}','{report}','{decision}','nota',null)")
        sql(f"""update public.testing_contribution_reviews
 set decided_at=clock_timestamp()-interval '{days} days' where contribution_id='{report}'""")

    def text(body):
        return json.loads(sql(f"""select json_build_object('title',c.title,'body',c.body,
 'adjuntos',(select count(*) from public.testing_contribution_attachments a where a.contribution_id=c.id))
 from public.testing_contributions c where c.id='{body['report_id']}'"""))

    def intact(body):
        return {'title': body['title'], 'body': body['body'], 'adjuntos': 1}

    purged = {'title': GONE, 'body': GONE, 'adjuntos': 0}

    def tables_with(mark):
        """Todas las tablas propias donde aparece el texto, sea cual sea la columna."""
        return sql(f"""create temp table halladas(t text);
do $b$ declare r record; n bigint; begin
 for r in select c.oid::regclass t from pg_class c join pg_namespace n on n.oid=c.relnamespace
  where n.nspname in ('public','private','pilot_private') and c.relkind='r' loop
  execute format('select count(*) from %s x where x::text like %L',r.t,'%{mark}%') into n;
  if n>0 then insert into halladas values(r.t::text); end if;
 end loop; end $b$;
select coalesce(string_agg(t,',' order by t),'') from halladas""")

    def versions():
        """Cambia si la purga vuelve a escribir alguna fila."""
        return sql("""select string_agg(x,',' order by x) from (
 select 'c'||id||':'||xmin::text x from public.testing_contributions
 union all select 'f'||contribution_id||':'||xmin::text from public.testing_report_followup) t""")

    sql(f"""insert into private.clerk_issuers(issuer,authorized_parties,enabled)
 values('{ISSUER}',array['fixture'],true) on conflict do nothing""")
    owner, _ = person()
    sql(f"""insert into public.operational_access_assignments(user_id,role,status,policy_version,granted_at,granted_by,grant_reason,correlation_id)
 values('{owner}','owner','active',1,now(),'fixture','fixture',gen_random_uuid())""")
    tester, subject = person('tester')
    neighbour, _ = person('tester')

    mark = 'CADUCADO-' + uuid.uuid4().hex
    fixed_mark = 'ARREGLADO-' + uuid.uuid4().hex
    old, old_send = send(tester, mark)
    fixed, fixed_send = send(tester, fixed_mark)
    young, young_send = send(tester, 'RECIENTE')
    undecided, undecided_send = send(tester, 'SINDECIDIR')
    other, other_send = send(neighbour, 'VECINO')
    for statement in (old_send, fixed_send, young_send, undecided_send, other_send):
        sql(statement)
    decide(old, 90)
    decide(fixed, 90, 'accepted')
    # El panel copia el título al marcar «arreglado».
    sql(f"select private.native_admin_review_report('{owner}','{fixed['report_id']}','fixed','1.2.3',null)")
    decide(young, 89)
    decide(other, 1)
    same(tables_with(fixed_mark), 'testing_contributions,testing_report_followup', 'antes hay dos copias del título')

    sql(PURGE)
    if not migrated:
        for body in (old, fixed):
            row = text(body)
            same((row['title'], row['body']), (body['title'], body['body']), 'sin la migración el texto sigue')
        return

    same(text(old), purged, 'a los 90 días no queda texto ni registro')
    same(text(fixed), purged, 'tampoco en un informe arreglado')
    same(tables_with(mark), '', 'ni rastro en ninguna tabla')
    same(tables_with(fixed_mark), '', 'ni en la copia de «arreglado»')
    same(text(young), intact(young), 'a los 89 días sigue')
    same(text(undecided), intact(undecided), 'sin decidir no se toca')
    same(text(other), intact(other), 'el otro tester no se ve afectado')

    for body in (old, fixed):
        item = json.loads(sql(f"select item from private.native_admin_reports('{ISSUER}') "
                              f"where item->>'report_id'='{body['report_id']}'"))
        same((item['title'], item['action_text']), (GONE, GONE), 'el panel dice que se borró')
    claims = json.dumps({'role': 'authenticated', 'iss': ISSUER, 'sub': subject,
                         'sid': 'sess_fixture', 'azp': 'fixture'})
    mine = json.loads(sql(f"set request.jwt.claims='{claims}'; set role authenticated; "
                          "select public.testing_participation_current_v2('testers')"))
    titles = {item['id']: item['title'] for item in mine['contributions']}
    same((titles[old['report_id']], titles[young['report_id']]), (GONE, young['title']),
         '«Mis informes» lo dice')
    summary = sql(f"""select reviewed_title||'|'||reviewed_summary from public.testing_report_followup
 where contribution_id='{fixed['report_id']}'""")
    same(summary, f'{GONE}|{GONE}', 'resumen de «arreglado» sin texto')
    same(json.loads(sql(old_send))['idempotent'], True, 'reenviar el mismo informe no falla')
    same(text(old), purged, 'ni devuelve el texto')

    before = versions()
    sql(PURGE)
    same(versions(), before, 'repetir la purga no cambia nada')

    # Marcar «arreglado» después de borrar copia la frase, no el texto.
    late, late_send = send(neighbour, 'TARDE')
    sql(late_send)
    decide(late, 90, 'accepted')
    sql(PURGE)
    sql(f"select private.native_admin_review_report('{owner}','{late['report_id']}','fixed','1.2.4',null)")
    same(sql(f"""select reviewed_title from public.testing_report_followup
 where contribution_id='{late['report_id']}'"""), GONE, 'arreglar después no resucita nada')
