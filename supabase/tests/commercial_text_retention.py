"""El texto del tester se borra a los 90 días de decidir el informe, o a los
180 de recibirlo si sigue sin decidir.

Lo llaman run-commercial-local.py (CI) y run-report-with-log-local.py.
Nunca recibe una conexión de fuera.
"""
import json
import uuid
from types import SimpleNamespace

from commercial_report_with_log import changed, combined

STEM = '20261228010000_texto_del_tester_90_dias'
GONE = 'Texto borrado a los 90 días'
ISSUER = 'https://report-retention.clerk.invalid'
PURGE = 'select private.testing_contribution_purge_evidence()'
STEM_180 = '20261228020000_texto_sin_decidir_180_dias'
GONE_180 = 'Texto borrado a los 180 días'


def fixtures(conn, run):
    """Cuentas, envíos y lecturas que comparten los dos plazos."""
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
    return SimpleNamespace(sql=sql, same=same, person=person, send=send, decide=decide, text=text,
                           intact=intact, tables_with=tables_with, versions=versions, owner=owner)


def run_text_retention(conn, run, migrated=True):
    f = fixtures(conn, run)
    sql, same, person, send, decide = f.sql, f.same, f.person, f.send, f.decide
    text, intact, tables_with, versions, owner = f.text, f.intact, f.tables_with, f.versions, f.owner
    purged = {'title': GONE, 'body': GONE, 'adjuntos': 0}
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


def run_undecided_retention(conn, run, migrated=True):
    f = fixtures(conn, run)
    sql, same, person, send, decide = f.sql, f.same, f.person, f.send, f.decide
    text, intact, owner = f.text, f.intact, f.owner
    purged = {'title': GONE_180, 'body': GONE_180, 'adjuntos': 0}
    marks = []

    def report(age, state=None, decided_ago=None):
        """Un informe recibido hace `age` días, de una cuenta propia."""
        marks.append('PLAZO-' + uuid.uuid4().hex)
        body, statement = send(person('tester')[0], marks[-1])
        sql(statement)
        key = body['report_id']
        sql(f"""update public.testing_contributions
 set created_at=clock_timestamp()-interval '{age} days' where id='{key}'""")
        if state:
            # La importación antigua escribió estados sin pasar por la revisión.
            sql(f"""alter table public.testing_contributions disable trigger testing_report_status;
update public.testing_contributions set state='{state}' where id='{key}';
alter table public.testing_contributions enable trigger testing_report_status""")
        if decided_ago is not None:
            decide(body, decided_ago)
        return body

    def campaign(age):
        """Los enviados del 19/10 al 30/11 caducan antes, el 31/01/2027."""
        return sql(f"""select clock_timestamp()-interval '{age} days' >= '2026-10-19+00'
 and clock_timestamp()-interval '{age} days' < '2026-12-01+00' and clock_timestamp() >= '2027-01-31+00'""") == 't'

    young = [(report(179), 179, 'día 179 recibido'), (report(179, 'reviewing'), 179, 'día 179 en curso'),
             (report(179, 'accepted'), 179, 'día 179 aceptado sin fecha'),
             (report(181, decided_ago=2), 181, 'decidido el día 179'),
             (report(181, decided_ago=89), 181, 'decidido hace 89 días')]
    late = [(report(181), 'día 181 recibido'), (report(181, 'reviewing'), 'día 181 en curso'),
            # Los importados del sistema antiguo no traen fecha de decisión.
            (report(181, 'accepted'), 'día 181 aceptado sin fecha'),
            (report(181, 'declined'), 'día 181 rechazado sin fecha'),
            (report(181, 'spam'), 'día 181 spam sin fecha'),
            (report(181, 'fixed'), 'día 181 arreglado sin fecha'),
            (report(182, decided_ago=1), 'decidido el día 181, después del plazo')]
    early = report(200, decided_ago=190)
    reopened = report(181)
    for status in ('in_review', 'submitted'):
        sql(f"select private.native_admin_review_report('{owner}','{reopened['report_id']}','{status}',null,null)")
    late.append((reopened, 'día 181 puesto en curso y devuelto a recibido'))
    already = report(181)
    # chr(237): en Windows una tilde en la orden de psql no llega en UTF-8.
    ascii_gone = GONE.replace('í', "'||chr(237)||'").join("''")
    sql(f"""update public.testing_contributions set title={ascii_gone}, body={ascii_gone}
 where id='{already['report_id']}'""")

    sql(PURGE)
    if not migrated:
        for body, name in late:
            same(text(body)['title'], body['title'], f'sin la migración sigue: {name}')
        return

    for body, age, name in young:
        if not campaign(age):
            same(text(body), intact(body), f'se conserva: {name}')
    for body, name in late:
        same(text(body), purged, f'se borra: {name}')
        same(f.tables_with(body['title'].split()[0]), '', f'sin rastro: {name}')
    same(text(early), {'title': GONE, 'body': GONE, 'adjuntos': 0}, 'decidido el día 10: plazo de 90 días')
    same((text(already)['title'], text(already)['body']), (GONE, GONE), 'lo ya borrado no cambia de frase')
    same(sql(f"""select count(*) from public.testing_contributions c join public.testing_report_followup f
 on f.contribution_id=c.id where c.id='{late[0][0]['report_id']}'"""), '1', 'el registro queda para contar')

    before = f.versions()
    sql(PURGE)
    same(f.versions(), before, 'repetir la purga no cambia nada')

    for role in ('anon', 'authenticated', 'service_role', 'vantare_triage'):
        same(sql(f"""select has_function_privilege('{role}',
 'private.testing_contribution_purge_evidence()','execute')"""), 'f', f'{role} no puede purgar')

    def review(body, status, version='null', note="'nota'"):
        sql(f"select private.native_admin_review_report('{owner}','{body['report_id']}','{status}',{version},{note})")

    def item(body):
        row = json.loads(sql(f"select item from private.native_admin_reports('{ISSUER}') "
                             f"where item->>'report_id'='{body['report_id']}'"))
        return row['status'], row['title'], row['action_text']

    # Decidir un informe ya borrado funciona y no resucita ni reescribe nada.
    one, two = late[0][0], late[1][0]
    review(one, 'validated')
    review(one, 'fixed', "'1.2.5'")
    review(two, 'rejected')
    same(item(one), ('fixed', GONE_180, GONE_180), 'se puede aceptar y arreglar; el panel lo dice')
    same(item(two), ('rejected', GONE_180, GONE_180), 'se puede rechazar')
    same(sql(f"""select reviewed_title||'|'||reviewed_summary from public.testing_report_followup
 where contribution_id='{one['report_id']}'"""), f'{GONE_180}|{GONE_180}', '«arreglado» copia la frase')
    sql(f"""update public.testing_contribution_reviews set decided_at=clock_timestamp()-interval '0 days'
 where contribution_id='{two['report_id']}'""")
    before = f.versions()
    sql(PURGE)
    same(f.versions(), before, 'purgar después de decidir no cambia nada')
