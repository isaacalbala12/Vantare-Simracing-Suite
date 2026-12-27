"""Compras sin cuenta (#1506): casos y carreras reales, solo en bases desechables.

Lo llaman run-commercial-local.py (CI) y run-unclaimed-purchases-local.py.
Nunca recibe una conexión de fuera.
"""
import json
import subprocess
import time
import uuid

STEMS = ('20261227010000_compras_sin_cuenta', '20261227030000_devolver_compra_sin_cuenta',
         '20261227040000_correo_compra_devuelta')
ISSUER = 'https://unclaimed-purchases.clerk.invalid'
# Todo lo que existe, con su definición y sus permisos.
CATALOG = """select jsonb_object_agg(k,v)::text from (
 select 'f '||p.oid::regprocedure::text k, md5(pg_get_functiondef(p.oid)||coalesce(p.proacl::text,'')) v
  from pg_proc p join pg_namespace n on n.oid=p.pronamespace
  where n.nspname in ('public','private') and p.prokind='f'
 union all select 'r '||c.oid::regclass::text, md5(c.relkind::text||coalesce(c.relacl::text,'')||c.relrowsecurity::text||
   coalesce((select string_agg(a.attname||format_type(a.atttypid,a.atttypmod)||a.attnotnull||coalesce(a.attacl::text,''),',' order by a.attnum)
    from pg_attribute a where a.attrelid=c.oid and a.attnum>0 and not a.attisdropped),''))
  from pg_class c join pg_namespace n on n.oid=c.relnamespace where n.nspname in ('public','private')
 union all select 'c '||c.conrelid::regclass::text||' '||c.conname, md5(pg_get_constraintdef(c.oid))
  from pg_constraint c join pg_namespace n on n.oid=c.connamespace where n.nspname in ('public','private') and c.conrelid<>0
 union all select 't '||t.tgrelid::regclass::text||' '||t.tgname, md5(pg_get_triggerdef(t.oid))
  from pg_trigger t join pg_class c on c.oid=t.tgrelid join pg_namespace n on n.oid=c.relnamespace
  where n.nspname in ('public','private') and not t.tgisinternal
) x"""


def catalog(run, conn):
    return json.loads(run('psql', *conn, '-c', CATALOG))


def assert_only_new(before, after):
    changed = [k for k, v in before.items() if after.get(k) != v]
    assert not changed, 'la migración toca objetos existentes: ' + ', '.join(changed)
    new = sorted(k for k in after if k not in before)
    assert new and all('unclaimed_' in k or 'unclaimed_purchase' in k for k in new), new
    return new


def run_unclaimed_purchases(bin_path, conn, env, run, out):
    quiet = [*conn, '-q']
    log = []

    def sql(statement):
        return run('psql', *quiet, '-c', statement).strip()

    def check(condition, name, detail=''):
        log.append(('PASS ' if condition else 'FAIL ') + name + (f': {detail}' if not condition else ''))
        assert condition, f'{name}: {detail}'

    def same(actual, expected, name):
        check(actual == expected, name, f'{actual!r} != {expected!r}')

    def account():
        value = str(uuid.uuid4())
        sql(f"""insert into public.profiles(id,email) values('{value}','{value}@example.invalid');
insert into public.account_identities(issuer,subject,account_id,user_event_at)
 values('{ISSUER}','user_{value.replace('-', '')}','{value}','2026-12-01');""")
        return value

    def note(purchase, kind='order', resource=None, checkout=None, customer=None,
             pending=True, at='2026-12-20T10:00Z', amount='599'):
        text = lambda v: 'null' if v is None else f"'{v}'"
        sql(f"""select public.billing_note_unclaimed_purchase('sandbox','{kind}','{resource or purchase}',
 '{purchase}',{text(checkout)},{text(customer)},'product',{amount},'eur',{str(pending).lower()},'{at}')""")

    def purchase(**changes):
        ids = {'checkout': str(uuid.uuid4()), 'customer': str(uuid.uuid4())}
        ids.update(changes)
        value = str(uuid.uuid4())
        note(value, **ids)
        return value, {k: ids[k] for k in ('checkout', 'customer')}

    def assign_sql(value, owner):
        return ("select public.billing_assign_unclaimed_purchase("
                f"'sandbox','{value}','{owner}','pro_monthly','dueno',array['cuenta','compra','pago'])")

    def assign(value, owner):
        return sql(assign_sql(value, owner))

    def listed(value=None):
        rows = json.loads(sql("select public.billing_list_unclaimed_purchases('sandbox'"
                              + (f",'{value}'" if value else '') + ')::text'))
        return rows

    def bindings(checkout):
        return sql("select coalesce(string_agg(user_id::text,','),'') from public.billing_checkout_bindings"
                   f" where environment='sandbox' and provider_checkout_id='{checkout}'")

    def notices(value):
        return sql("select count(*) from private.billing_owner_notices where environment='sandbox'"
                   " and code='compra_sin_cuenta' and correlation_hash="
                   f"encode(sha256(convert_to('{value}:compra_sin_cuenta','UTF8')),'hex')")

    def delete_sql(owner):
        return (f"select public.apply_clerk_user_event('delete-{owner}',repeat('c',64),'{ISSUER}',"
                f"'user_{owner.replace('-', '')}','user.deleted','2026-12-27T00:00Z',null)")

    sql(f"insert into private.clerk_issuers(issuer,authorized_parties,enabled)"
        f" values('{ISSUER}',array['https://app.invalid'],true) on conflict do nothing")

    # --- Permisos: cerrado a clientes, y al servidor salvo por las funciones ---
    for table in ('billing_unclaimed_purchases', 'billing_unclaimed_assignments',
                  'billing_unclaimed_refunds', 'billing_unclaimed_refund_policy', 'billing_unclaimed_mails'):
        for role in ('anon', 'authenticated', 'service_role'):
            same(sql(f"""select bool_or(has_table_privilege('{role}','private.{table}',p))
 from unnest(array['select','insert','update','delete','truncate','references','trigger']) p"""), 'f',
                 f'{role} sin permisos sobre {table}')
        same(sql(f"select relrowsecurity from pg_class where oid='private.{table}'::regclass"), 't', f'{table} con RLS')
    functions = ("billing_note_unclaimed_purchase(text,text,text,text,text,text,text,bigint,text,boolean,timestamptz)",
                 "billing_list_unclaimed_purchases(text,text)",
                 "billing_assign_unclaimed_purchase(text,text,uuid,text,text,text[])",
                 "billing_claim_unclaimed_refund(text,uuid)",
                 "billing_confirm_unclaimed_refund(text,text,uuid)",
                 "billing_finish_unclaimed_refund(text,text,uuid,text,text)",
                 "billing_claim_unclaimed_mail(text,uuid)",
                 "billing_finish_unclaimed_mail(text,text,uuid,text)")
    for function in functions:
        for role, expected in (('anon', 'f'), ('authenticated', 'f'), ('service_role', 't')):
            same(sql(f"select has_function_privilege('{role}','public.{function}','execute')"), expected,
                 f'{role} {function.split("(")[0]}={expected}')
    # Y comprobado intentándolo, no solo leyendo el catálogo.
    for role in ('anon', 'authenticated'):
        for attempt in ('select * from private.billing_unclaimed_purchases',
                        'select * from private.billing_unclaimed_assignments',
                        "select public.billing_list_unclaimed_purchases('sandbox')",
                        'update private.billing_unclaimed_refund_policy set enabled=true',
                        "select public.billing_claim_unclaimed_refund('sandbox',gen_random_uuid())",
                        assign_sql('x', str(uuid.uuid4()))):
            result = subprocess.run([str(bin_path / 'psql'), *quiet, '-c', f'set role {role}', '-c', attempt],
                                    env=env, capture_output=True, text=True, encoding='utf-8', errors='replace')
            check(result.returncode != 0 and '42501' in result.stderr, f'{role} rechazado: {attempt[:60]}',
                  result.stdout + result.stderr)
    columns = sql("""select string_agg(attname,',' order by attname) from pg_attribute
 where attrelid in ('private.billing_unclaimed_purchases'::regclass,'private.billing_unclaimed_assignments'::regclass)
  and attnum>0 and not attisdropped""").split(',')
    check(not [c for c in columns if any(w in c for w in ('mail', 'name', 'user', 'account'))],
          'sin correo, nombre ni cuenta en las tablas', columns)

    # --- Guardar y avisar ---
    value, ids = purchase()
    same(notices(value), '1', 'compra única: un aviso')
    note(value, **ids)
    same((notices(value), len(listed(value))), ('1', 1), 'aviso repetido: ni otra fila ni otro correo')
    row = listed(value)[0]
    check(row['notice_id'] and row['order_ids'] == [value] and row['needs_action'], 'la lista casa compra y aviso', row)

    sub, ids = purchase(kind='subscription', amount='null')
    first, renewal = str(uuid.uuid4()), str(uuid.uuid4())
    note(sub, resource=first, **ids)
    note(sub, resource=renewal, customer=ids['customer'], at='2027-01-20T10:00Z')
    row = listed(sub)[0]
    same((notices(sub), len(row['order_ids']), row['subscription_id'], row['net_amount']), ('1', 2, sub, 1198),
         'suscripción, primer pago y renovación: una compra y un aviso')

    late, ids = purchase(at='2026-12-20T12:00Z')
    note(late, pending=False, at='2026-12-20T13:00Z', **ids)
    note(late, pending=True, at='2026-12-20T12:00Z', **ids)
    same(listed(late)[0]['needs_action'], False, 'un aviso atrasado no reabre una compra devuelta')
    check(late not in [r['purchase_id'] for r in listed()], 'la compra devuelta sale de la lista')
    quiet_one, _ = purchase(pending=False)
    same(notices(quiet_one), '0', 'sin nada que resolver no hay correo')
    trial, _ = purchase(kind='subscription', amount='null')
    same(notices(trial), '1', 'prueba gratis: hay aviso')
    sql("update private.billing_owner_notices set delivered_at=now()-interval '31 days' where code='compra_sin_cuenta'")
    sql("select public.billing_checkout_maintenance('sandbox')")
    same(notices(trial), '0', 'el aviso entregado caduca a los 30 días')
    note(trial, kind='subscription', amount='null')
    same(notices(trial), '1', 'y se repite mientras siga sin resolver')

    # --- Asignar ---
    owner, other = account(), account()
    value, ids = purchase()
    same(assign(value, owner), 'assigned', 'asignación')
    same(bindings(ids['checkout']), owner, 'la compra queda en su cuenta')
    same(sql(f"select user_id from public.billing_customers where provider_customer_id='{ids['customer']}'"), owner,
         'el cliente de Polar queda en su cuenta')
    same(sql(f"select actor||':'||array_to_string(proofs,'+') from private.billing_unclaimed_assignments where purchase_id='{value}'"),
         'dueno:cuenta+compra+pago', 'queda quién y con qué pruebas')
    check(value not in [r['purchase_id'] for r in listed()], 'la compra asignada sale de la lista')
    same(assign(value, owner), 'already_assigned', 'repetir la asignación no hace nada')
    same(assign(value, other), 'assigned_to_other_account', 'otra cuenta no se la lleva')
    result = subprocess.run([str(bin_path / 'psql'), *quiet, '-c', "update public.billing_checkout_bindings"
        f" set user_id='{other}' where provider_checkout_id='{ids['checkout']}'"], env=env, capture_output=True, text=True, encoding='utf-8', errors='replace')
    check('account_owner_is_immutable' in result.stderr, 'ni se puede mover después', result.stderr)
    sql("delete from private.billing_owner_notices where code='compra_sin_cuenta'")
    note(value, **ids)
    same(notices(value), '0', 'una compra asignada no vuelve a avisar')

    more, _ = purchase(customer=ids['customer'])
    same(assign(more, other), 'customer_of_other_account', 'cliente de Polar de otra cuenta')
    same(assign(more, owner), 'assigned', 'segunda compra del mismo cliente a su cuenta')
    foreign, _ = purchase()
    same(assign(foreign, owner), 'account_has_other_customer', 'cuenta que ya tiene otro cliente de Polar')
    without, _ = purchase(checkout=None)
    same(assign(without, other), 'purchase_without_checkout', 'pedido creado a mano, sin checkout_id')
    same(assign(late, other), 'purchase_closed', 'compra ya devuelta')
    same(assign('no-existe', other), 'purchase_not_found', 'compra desconocida')
    same(assign(foreign, str(uuid.uuid4())), 'account_not_found', 'cuenta desconocida')
    sql(f"insert into private.admin_account_blocks(account_id,blocked,reason) values('{other}',true,'prueba')")
    same(assign(foreign, other), 'account_blocked', 'cuenta bloqueada')
    mixed, _ = purchase()
    note(mixed, resource=str(uuid.uuid4()), checkout=str(uuid.uuid4()), customer=str(uuid.uuid4()))
    fresh = account()
    same(assign(mixed, fresh), 'purchase_inconsistent', 'datos contradictorios')
    gone = account()
    sql(delete_sql(gone))
    same(assign(foreign, gone), 'account_deleted', 'cuenta borrada')
    opened, attempt = str(uuid.uuid4()), str(uuid.uuid4())
    sql(f"""select * from public.claim_billing_checkout_attempt('{fresh}','{attempt}','pro_monthly','sandbox','fixture');
update public.billing_checkout_attempts set recovery_checkout_id='{opened}' where attempt_id='{attempt}'""")
    own, _ = purchase(checkout=opened)
    same(assign(own, account()), 'vantare_checkout', 'pago abierto desde Vantare: sigue su propio circuito')
    for bad in (f"'sandbox','{foreign}','{fresh}','pro_monthly','dueno',array[]::text[]",
                f"'otro','{foreign}','{fresh}','pro_monthly','dueno',array['pago']",
                f"'sandbox','{foreign}',null,'pro_monthly','dueno',array['pago']"):
        result = subprocess.run([str(bin_path / 'psql'), *quiet, '-c',
            f'select public.billing_assign_unclaimed_purchase({bad})'], env=env, capture_output=True, text=True, encoding='utf-8', errors='replace')
        check('unclaimed_assignment_invalid' in result.stderr, 'petición incompleta rechazada', result.stderr)
    same(sql("select count(*) from private.billing_unclaimed_assignments a where not exists(select 1"
             " from public.billing_checkout_bindings b where b.provider_checkout_id=a.checkout_id)"), '0',
         'ninguna asignación a medias')

    # --- Carreras: la segunda transacción espera de verdad a la primera ---
    def race(first_sql, second_sql, name):
        tag = uuid.uuid4().hex[:12]
        holder = subprocess.Popen([str(bin_path / 'psql'), *quiet], env=env, stdin=subprocess.PIPE,
                                  stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, encoding='utf-8', errors='replace')
        waiter = None
        try:
            holder.stdin.write(f"set application_name='a-{tag}'; set statement_timeout='30s';\nbegin;\n{first_sql};\n")
            holder.stdin.flush()

            def wait(query, what):
                deadline = time.monotonic() + 20
                while sql(query) != '1':
                    assert time.monotonic() < deadline, f'{name}: {what}'
                    time.sleep(.02)  # Se mira el bloqueo real, no se elige la carrera por tiempo.
            wait("select count(*) from pg_stat_activity where state='idle in transaction'"
                 f" and application_name='a-{tag}' and query not ilike 'begin%'", 'la primera no llegó')
            waiter = subprocess.Popen([str(bin_path / 'psql'), *quiet, '-c',
                f"set application_name='b-{tag}'", '-c', "set statement_timeout='30s'", '-c', second_sql],
                env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, encoding='utf-8', errors='replace')
            wait("select count(*) from pg_stat_activity b join pg_stat_activity a on a.pid=any(pg_blocking_pids(b.pid))"
                 f" where b.application_name='b-{tag}' and a.application_name='a-{tag}'", 'la segunda no esperó')
            one, error = holder.communicate('commit;\n\\q\n', timeout=30)
            assert holder.returncode == 0, error
            two, error = waiter.communicate(timeout=30)
            assert waiter.returncode == 0, error
            return one.strip(), two.strip()
        finally:
            for process in (holder, waiter):
                if process and process.poll() is None:
                    process.kill()
                    process.communicate(timeout=10)

    left, right = account(), account()
    value, ids = purchase()
    same(race(assign_sql(value, left), assign_sql(value, right), 'dos cuentas'),
         ('assigned', 'assigned_to_other_account'), 'dos cuentas a la vez: solo una')
    same(bindings(ids['checkout']), left, 'dos cuentas a la vez: un solo dueño')
    value, _ = purchase()
    same(race(assign_sql(value, right), assign_sql(value, right), 'misma cuenta'),
         ('assigned', 'already_assigned'), 'la misma asignación dos veces a la vez')
    single = account()
    one, two = purchase()[0], purchase()[0]
    same(race(assign_sql(one, single), assign_sql(two, single), 'dos clientes'),
         ('assigned', 'account_has_other_customer'), 'dos compras de clientes distintos a la misma cuenta')
    gone = account()
    value, ids = purchase()
    same(race(delete_sql(gone), assign_sql(value, gone), 'borrado antes'), ('applied', 'account_deleted'),
         'borrado durante la asignación: no se asigna')
    same(bindings(ids['checkout']), '', 'borrado durante la asignación: sin rastro a medias')
    gone = account()
    value, ids = purchase()
    same(race(assign_sql(value, gone), delete_sql(gone), 'borrado después'), ('assigned', 'applied'),
         'asignación y borrado justo después: el borrado espera')
    same(assign(value, account()), 'assigned_to_other_account', 'la compra de una cuenta borrada no pasa a otra')

    # --- Devolución automática: a quién le toca y quién puede seguir ---
    def policy(enabled, cutoff):
        sql(f"update private.billing_unclaimed_refund_policy set enabled={enabled},cutoff_at={cutoff} where environment='sandbox'")

    def claim_sql(token):
        return f"select public.billing_claim_unclaimed_refund('sandbox','{token}')->>'purchase_id'"

    def confirm(value, token):
        return sql(f"select public.billing_confirm_unclaimed_refund('sandbox','{value}','{token}')")

    def finish(value, token, outcome, code='null'):
        return sql(f"select public.billing_finish_unclaimed_refund('sandbox','{value}','{token}','{outcome}',{code})")

    def refund_state(value):
        return sql(f"select state from private.billing_unclaimed_refunds where purchase_id='{value}'")

    def bind(checkout):
        sql("insert into public.billing_checkout_bindings(environment,provider_checkout_id,user_id,attempt_id,checkout_key,catalog_version)"
            f" values('sandbox','{checkout}','{account()}',gen_random_uuid(),'pro_monthly','fixture')")

    sql('delete from private.billing_unclaimed_purchases')
    value, ids = purchase()
    one, two = str(uuid.uuid4()), str(uuid.uuid4())
    for enabled, cutoff, name in (('false', 'now()', 'apagada'), ('true', 'null', 'sin fecha de corte')):
        policy(enabled, cutoff)
        same((sql(claim_sql(one)), sql('select count(*) from private.billing_unclaimed_refunds')), ('', '0'),
             f'devolución {name}: no toca nada')
    policy('true', 'now()')
    same(race(claim_sql(one), claim_sql(two), 'dos vueltas'), (value, ''), 'dos vueltas a la vez: solo una se la lleva')
    same((confirm(value, two), finish(value, two, 'refunded')), ('f', 'f'), 'quien no tiene el turno no devuelve ni cierra')
    same(confirm(value, one), 't', 'quien lo tiene sigue')
    policy('false', 'now()')
    same(confirm(value, one), 'f', 'apagar la para aunque ya la tuviera')
    policy('true', 'now()')
    sql(f"update private.billing_unclaimed_refunds set lease_until=now() where purchase_id='{value}'")
    same((confirm(value, one), finish(value, one, 'refunded')), ('f', 'f'), 'un turno caducado no vale')
    same(sql(claim_sql(two)), value, 'y otra vuelta la recoge')
    bind(ids['checkout'])
    same(confirm(value, two), 't', 'con dinero ya en marcha se termina, aunque se ligue después')
    same((finish(value, two, 'refunded'), refund_state(value), sql(claim_sql(one))), ('t', 'refunded', ''), 'devuelta: no vuelve a salir')
    value, ids = purchase()
    sql(claim_sql(one))
    bind(ids['checkout'])
    same((confirm(value, one), refund_state(value)), ('f', 'linked'), 'ligada tras cogerla: no se devuelve')
    value, _ = purchase()
    sql(claim_sql(one))
    same((finish(value, one, 'owner', "'compra_sin_cuenta_en_disputa'"), sql(claim_sql(two))), ('t', ''),
         'la que mira el dueño no vuelve a salir')
    policy('false', 'null')

    (out / 'unclaimed-purchases.log').write_text('\n'.join(log) + '\n', encoding='utf-8')
    print(f'compras sin cuenta: {len(log)} comprobaciones PASS', flush=True)
