-- Eliminar la cuenta pedido por la propia persona o desde la web de Clerk.
-- Solo depende del esquema que ya está en producción (hasta 20261024182517) y
-- sirve igual al final de la cadena completa.
begin;

-- Anotación de cada efecto externo. Va por identidad de Clerk y sin UUID de
-- cuenta porque se escribe después de la marca de borrado. Sin correo ni nombre.
create table private.account_deletion_log (
  id bigint generated always as identity primary key,
  issuer text not null,
  subject text not null,
  kind text not null check (kind in ('request', 'polar_cancel', 'clerk_delete', 'storage_cleanup')),
  target_hash text check (target_hash ~ '^[0-9a-f]{64}$'),
  outcome text not null check (outcome in ('started', 'succeeded', 'unknown', 'failed')),
  provider_status integer check (provider_status between 100 and 599),
  at timestamptz not null default clock_timestamp(),
  foreign key (issuer, subject) references public.account_identities(issuer, subject) on delete restrict
);
create index account_deletion_log_identity on private.account_deletion_log(issuer, subject, at);
revoke all on table private.account_deletion_log from public, anon, authenticated, service_role;

-- La cuenta sale siempre de la identidad que la función Edge ha verificado,
-- nunca de un identificador que mande el cliente. Con p_mark = false no borra:
-- comprueba quién puede y cuenta el intento. Con p_mark = true pone la marca
-- duradera. Devuelve lo que hay que cancelar.
create or replace function public.native_account_deletion(
  p_issuer text, p_subject text, p_environment text, p_mark boolean
) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare account uuid; deleted timestamptz; event text;
begin
  if p_issuer is null or p_subject is null or p_mark is null
    or p_environment is null or p_environment not in ('sandbox', 'production') then
    raise exception 'account_deletion_invalid' using errcode = '22023';
  end if;
  -- Mismo orden de cerrojos que los avisos de Clerk: identidad y después cuenta.
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended(p_issuer || chr(31) || p_subject, 0));
  select i.account_id into account from public.account_identities i
    where i.issuer = p_issuer and i.subject = p_subject;
  if account is null then
    account := private.resolve_account_identity(p_issuer, p_subject);
  end if;

  if not private.lock_account_write(account) then
    if exists (select 1 from public.operational_access_assignments a
      where a.user_id = account and a.role = 'owner' and a.status = 'active') then
      raise exception 'account_protected' using errcode = '55000';
    end if;
    if exists (select 1 from private.admin_account_blocks b where b.account_id = account and b.blocked) then
      raise exception 'native_account_blocked' using errcode = '42501';
    end if;
  end if;

  if not p_mark then
    if (select count(*) from private.account_deletion_log l
      where l.issuer = p_issuer and l.subject = p_subject and l.kind = 'request'
        and l.at > clock_timestamp() - interval '10 minutes') >= 10 then
      raise exception 'rate_limited' using errcode = '54000';
    end if;
    insert into private.account_deletion_log(issuer, subject, kind, outcome)
      values (p_issuer, p_subject, 'request', 'started');
  elsif not exists (select 1 from public.account_identities i
    where i.account_id = account and i.deleted_at is not null) then
    event := 'native-account-delete:' || account::text;
    perform public.apply_clerk_user_event(event,
      encode(sha256(convert_to(event, 'UTF8')), 'hex'),
      p_issuer, p_subject, 'user.deleted', clock_timestamp(), null);
  end if;

  select max(i.deleted_at) into deleted from public.account_identities i where i.account_id = account;
  return jsonb_build_object(
    'account_id', account,
    'deleted_at', deleted,
    -- Todas, también las que aquí constan como canceladas: la función Edge
    -- pregunta a Polar el estado de cada una antes de cancelar.
    'subscriptions', coalesce((select jsonb_agg(s.provider_subscription_id order by s.provider_subscription_id)
      from public.billing_subscriptions s
      where s.user_id = account and s.environment = p_environment and s.provider = 'polar'), '[]'::jsonb),
    -- Compras abiertas hace poco: podrían pagarse después del borrado.
    'checkouts', coalesce((select jsonb_agg(c.id order by c.id) from (
      select b.provider_checkout_id as id from public.billing_checkout_bindings b
        where b.user_id = account and b.environment = p_environment
          and b.created_at > now() - interval '2 days'
      union
      select t.provider_checkout_id from public.billing_checkout_attempts t
        where t.user_id = account and t.environment = p_environment
          and t.provider_checkout_id is not null and t.created_at > now() - interval '2 days'
    ) c), '[]'::jsonb)
  );
end $$;
revoke all on function public.native_account_deletion(text, text, text, boolean)
  from public, anon, authenticated, service_role;
grant execute on function public.native_account_deletion(text, text, text, boolean) to service_role;

create or replace function public.native_account_deletion_note(
  p_issuer text, p_subject text, p_kind text, p_target_hash text,
  p_outcome text, p_provider_status integer default null
) returns boolean
language plpgsql security definer set search_path = '' as $$
begin
  if p_kind is null or p_kind = 'request' then
    raise exception 'account_deletion_invalid' using errcode = '22023';
  end if;
  -- Solo se anotan efectos de una cuenta ya marcada como borrada.
  if not exists (select 1 from public.account_identities i
    where i.issuer = p_issuer and i.subject = p_subject and i.deleted_at is not null) then
    return false;
  end if;
  insert into private.account_deletion_log(issuer, subject, kind, target_hash, outcome, provider_status)
    values (p_issuer, p_subject, p_kind, p_target_hash, p_outcome, p_provider_status);
  return true;
end $$;
revoke all on function public.native_account_deletion_note(text, text, text, text, text, integer)
  from public, anon, authenticated, service_role;
grant execute on function public.native_account_deletion_note(text, text, text, text, text, integer) to service_role;

-- Cambio de equipo: el mismo error de siempre, y ahora dice cuál es (hint) y
-- desde cuándo se puede repetir (detail, ISO 8601 en UTC).
create or replace function public.reset_active_device(device_fingerprint text)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_user_id uuid;
  v_fp text := device_fingerprint;
  v_last_reset timestamptz;
begin
  if v_fp is null or v_fp !~ '^[0-9a-f]{64}$' then
    raise exception 'invalid_identity';
  end if;
  v_user_id := private.resolve_current_account();

  select device_row.last_reset_at into v_last_reset
  from public.devices device_row
  where device_row.user_id = v_user_id
  for update;

  if v_last_reset is not null and v_last_reset > now() - interval '24 hours' then
    raise exception 'rate_limit: solo 1 reset cada 24h' using
      hint = 'device_reset_cooldown',
      detail = to_char((v_last_reset + interval '24 hours') at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"');
  end if;

  insert into public.devices (
    user_id, fingerprint_hash, first_seen_at, last_seen_at, last_reset_at
  )
  values (v_user_id, v_fp, now(), now(), now())
  on conflict (user_id) do update
  set fingerprint_hash = excluded.fingerprint_hash,
      last_seen_at = excluded.last_seen_at,
      last_reset_at = excluded.last_reset_at;
end;
$$;
revoke all on function public.reset_active_device(text) from public, anon, authenticated, service_role;
grant execute on function public.reset_active_device(text) to authenticated;

commit;
