-- Borrado pedido por la propia persona. Funciona sobre el esquema de producción
-- y al final de la cadena completa; todo se deshace al terminar.
begin;
select no_plan();

insert into private.clerk_issuers(issuer,authorized_parties,enabled)
  values ('https://borrado.clerk.invalid',array['https://app.invalid'],true);
insert into public.profiles(id) values
  ('30490000-0000-4000-8000-000000000001'),('30490000-0000-4000-8000-000000000002'),
  ('30490000-0000-4000-8000-000000000003'),('30490000-0000-4000-8000-000000000004');
insert into public.account_identities(issuer,subject,account_id)
  select 'https://borrado.clerk.invalid','user_3049000000000000000000000' || n,
    ('30490000-0000-4000-8000-00000000000' || n)::uuid from generate_series(1,4) n;
insert into public.operational_access_assignments(user_id,role,status,policy_version,granted_at,granted_by,grant_reason,correlation_id)
  values ('30490000-0000-4000-8000-000000000003','owner','active',1,now(),'fixture','fixture','fixture-3049');
insert into private.admin_account_blocks(account_id,blocked) values ('30490000-0000-4000-8000-000000000004',true);
insert into public.billing_subscriptions(user_id,provider,provider_subscription_id,status,environment) values
  ('30490000-0000-4000-8000-000000000001','polar','sub-activa','active','sandbox'),
  ('30490000-0000-4000-8000-000000000001','polar','sub-vieja','canceled','sandbox'),
  ('30490000-0000-4000-8000-000000000001','polar','sub-produccion','active','production'),
  ('30490000-0000-4000-8000-000000000002','polar','sub-ajena','active','sandbox');

create function pg_temp.borrar(n int, mark boolean) returns jsonb language sql as $$
  select public.native_account_deletion('https://borrado.clerk.invalid',
    'user_3049000000000000000000000' || n, 'sandbox', mark) $$;
create function pg_temp.borrada(n int) returns boolean language sql as $$
  select exists(select 1 from public.account_identities
    where subject = 'user_3049000000000000000000000' || n and deleted_at is not null) $$;

select ok(not has_function_privilege('authenticated','public.native_account_deletion(text,text,text,boolean)','execute')
  and not has_function_privilege('anon','public.native_account_deletion(text,text,text,boolean)','execute')
  and has_function_privilege('service_role','public.native_account_deletion(text,text,text,boolean)','execute')
  and not has_function_privilege('authenticated','public.native_account_deletion_note(text,text,text,text,text,integer)','execute')
  and not has_function_privilege('anon','public.native_account_deletion_note(text,text,text,text,text,integer)','execute')
  and not has_table_privilege('service_role','private.account_deletion_log','select'),
  'solo el servidor llega al borrado y nadie lee el registro por la API');
select ok((select bool_and(prosecdef and proconfig @> array['search_path=""']) from pg_proc
  where proname in ('native_account_deletion','native_account_deletion_note')),
  'security definer con search_path vacío');

select is(pg_temp.borrar(1,false)->'subscriptions', '["sub-activa","sub-vieja"]'::jsonb,
  'devuelve solo lo suyo y del entorno pedido');
select ok(not pg_temp.borrada(1), 'comprobar no marca');
select is(public.native_account_deletion_note('https://borrado.clerk.invalid','user_30490000000000000000000001',
  'polar_cancel',repeat('a',64),'started'), false, 'sin marca no se anota ningún efecto');

select throws_ok($$select pg_temp.borrar(3,false)$$, '55000', 'account_protected', 'la cuenta del dueño no se comprueba');
select throws_ok($$select pg_temp.borrar(3,true)$$, '55000', 'account_protected', 'ni se borra');
select throws_ok($$select pg_temp.borrar(4,true)$$, '42501', 'native_account_blocked', 'una cuenta bloqueada no se borra');
select ok(not pg_temp.borrada(3) and not pg_temp.borrada(4), 'siguen vivas');

select is(pg_temp.borrar(1,true)->'subscriptions', '["sub-activa","sub-vieja"]'::jsonb,
  'tras la marca las suscripciones siguen a la vista');
select ok(pg_temp.borrada(1) and not pg_temp.borrada(2), 'marca solo la cuenta del token');
select is(pg_temp.borrar(1,true)->>'deleted_at', pg_temp.borrar(1,false)->>'deleted_at',
  'repetir no cambia la marca');
select is(public.native_account_deletion_note('https://borrado.clerk.invalid','user_30490000000000000000000001',
  'polar_cancel',repeat('a',64),'succeeded',200), true, 'el efecto queda anotado');
select throws_ok($$select public.native_account_deletion_note('https://borrado.clerk.invalid',
  'user_30490000000000000000000001','request',null,'started')$$, '22023', 'account_deletion_invalid',
  'el cupo no se puede rellenar por la anotación');

select is(pg_temp.borrar(9,true)->'subscriptions', '[]'::jsonb, 'identidad que nunca entró: se crea y se marca');
select ok(pg_temp.borrada(9), 'queda marcada y no puede resucitar');

select lives_ok($$select pg_temp.borrar(2,false) from generate_series(1,10)$$, 'diez intentos en diez minutos');
select throws_ok($$select pg_temp.borrar(2,false)$$, '54000', 'rate_limited', 'el undécimo se frena');
select ok(not pg_temp.borrada(2), 'y no borra nada');

-- Cambio de equipo: el error dice cuál es y desde cuándo se puede.
set local request.jwt.claims = '{"iss":"https://borrado.clerk.invalid","sub":"user_30490000000000000000000002","role":"authenticated","sid":"sess_3049","azp":"https://app.invalid"}';
select lives_ok($$select public.reset_active_device(repeat('a',64))$$, 'primer cambio de equipo');
create function pg_temp.segundo_cambio() returns jsonb language plpgsql as $$
declare mensaje text; pista text; detalle text;
begin
  perform public.reset_active_device(repeat('b',64));
  return null;
exception when raise_exception then
  get stacked diagnostics mensaje = message_text, pista = pg_exception_hint, detalle = pg_exception_detail;
  return jsonb_build_object('mensaje', mensaje, 'pista', pista, 'detalle', detalle);
end $$;
select is(pg_temp.segundo_cambio(), (select jsonb_build_object(
  'mensaje', 'rate_limit: solo 1 reset cada 24h', 'pista', 'device_reset_cooldown',
  'detalle', to_char((last_reset_at + interval '24 hours') at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'))
  from public.devices where user_id = '30490000-0000-4000-8000-000000000002'),
  'el segundo cambio dice desde cuándo se puede');

select * from finish();
rollback;
