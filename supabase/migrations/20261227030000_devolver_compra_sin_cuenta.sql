-- #1506: una compra pagada en Polar sin cuenta de Vantare se devuelve entera y
-- se cancela sola. Todo son objetos nuevos: la cola de compensaciones que ya
-- existe, y su interruptor, no cambian.
begin;

-- Interruptor propio. Apagado, o sin fecha de corte, no se devuelve nada.
create table private.billing_unclaimed_refund_policy (
  environment text primary key check (environment in ('sandbox', 'production')),
  enabled boolean not null default false,
  -- Una compra hecha en Polar antes de esta fecha nunca se devuelve sola.
  cutoff_at timestamptz
);
insert into private.billing_unclaimed_refund_policy(environment) values ('sandbox'), ('production');
alter table private.billing_unclaimed_refund_policy enable row level security;
revoke all on table private.billing_unclaimed_refund_policy from public, anon, authenticated, service_role;

-- Una fila por compra (la suscripción con todos sus cobros, o el pago único).
create table private.billing_unclaimed_refunds (
  environment text not null check (environment in ('sandbox', 'production')),
  purchase_id text not null check (length(purchase_id) between 1 and 128),
  reason text not null default 'purchase_without_account' check (reason = 'purchase_without_account'),
  -- owner: no se devuelve sola, la mira el dueño. linked: acabó en una cuenta.
  state text not null default 'refunding' check (state in ('refunding', 'refunded', 'linked', 'owner')),
  -- Desde aquí puede haber dinero devuelto en Polar: ya no hay marcha atrás.
  money_started_at timestamptz,
  finished_at timestamptz,
  attempt_count integer not null default 0,
  next_attempt_at timestamptz not null default now(),
  lease_token uuid,
  lease_until timestamptz,
  last_code text check (last_code ~ '^[a-z0-9_]{1,64}$'),
  created_at timestamptz not null default now(),
  primary key (environment, purchase_id)
);
alter table private.billing_unclaimed_refunds enable row level security;
revoke all on table private.billing_unclaimed_refunds from public, anon, authenticated, service_role;

-- La compra ya es de una cuenta, o se abrió desde Vantare y tiene su circuito.
create or replace function private.unclaimed_purchase_linked(p_environment text, p_purchase_id text)
returns boolean
language sql stable security definer set search_path = '' as $$
  select exists (
    select 1 from private.billing_unclaimed_purchases u
    where u.environment = p_environment and u.purchase_id = p_purchase_id and u.checkout_id is not null
      and (exists (select 1 from public.billing_checkout_bindings b
          where b.environment = p_environment and b.provider_checkout_id = u.checkout_id)
        or exists (select 1 from public.billing_checkout_attempts t
          where t.environment = p_environment
            and u.checkout_id in (t.provider_checkout_id, t.recovery_checkout_id::text)))
  )
$$;
revoke all on function private.unclaimed_purchase_linked(text, text) from public, anon, authenticated, service_role;

-- Entrega una compra a una sola vuelta. No autoriza a mover dinero: eso lo hace
-- billing_confirm_unclaimed_refund justo antes de cada orden a Polar.
create or replace function public.billing_claim_unclaimed_refund(p_environment text, p_token uuid)
returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  policy private.billing_unclaimed_refund_policy;
  job private.billing_unclaimed_refunds;
  candidate record;
begin
  if p_environment is null or p_environment not in ('sandbox', 'production') or p_token is null then
    raise exception 'invalid_unclaimed_refund_claim' using errcode = '22023';
  end if;
  select * into policy from private.billing_unclaimed_refund_policy p where p.environment = p_environment;
  if not coalesce(policy.enabled, false) or policy.cutoff_at is null then return null; end if;

  for candidate in
    select p.purchase_id, p.last_charge_at
    from (
      select u.purchase_id, min(u.first_seen_at) as seen_at, bool_or(u.needs_action) as pending,
        max(u.first_seen_at) filter (where u.resource_type = 'order' and u.needs_action) as last_charge_at
      from private.billing_unclaimed_purchases u
      where u.environment = p_environment
      group by u.purchase_id
    ) p
    left join private.billing_unclaimed_refunds r
      on r.environment = p_environment and r.purchase_id = p.purchase_id
    where (r.purchase_id is null and p.pending)
      or (r.state = 'refunding' and r.next_attempt_at <= now() and (r.lease_until is null or r.lease_until <= now()))
      -- Un cobro que apareció después de darla por devuelta.
      or (r.state = 'refunded' and p.last_charge_at > r.finished_at)
    order by coalesce(r.next_attempt_at, p.seen_at), p.purchase_id
    limit 20
  loop
    insert into private.billing_unclaimed_refunds(environment, purchase_id)
      values (p_environment, candidate.purchase_id) on conflict do nothing;
    select * into job from private.billing_unclaimed_refunds r
      where r.environment = p_environment and r.purchase_id = candidate.purchase_id
      for update skip locked;
    -- Otra vuelta la tiene, o acaba de terminarla.
    continue when not found or job.lease_until > now() or not (
      (job.state = 'refunding' and job.next_attempt_at <= now())
      or (job.state = 'refunded' and candidate.last_charge_at > job.finished_at));
    if job.money_started_at is null
      and private.unclaimed_purchase_linked(p_environment, candidate.purchase_id) then
      update private.billing_unclaimed_refunds r set state = 'linked', finished_at = now(), lease_token = null, lease_until = null
        where r.environment = p_environment and r.purchase_id = candidate.purchase_id;
      continue;
    end if;
    update private.billing_unclaimed_refunds r set state = 'refunding',
        attempt_count = case when job.state = 'refunded' then 1 else r.attempt_count + 1 end,
        lease_token = p_token, lease_until = now() + interval '2 minutes'
      where r.environment = p_environment and r.purchase_id = candidate.purchase_id
      returning * into job;
    return jsonb_build_object(
      'environment', p_environment, 'purchase_id', job.purchase_id, 'reason', job.reason,
      'attempt_count', job.attempt_count, 'cutoff_at', policy.cutoff_at,
      -- Los cobros que ya conocemos: Polar tiene que enseñarlos todos.
      'order_ids', (select coalesce(jsonb_agg(u.resource_id), '[]') from private.billing_unclaimed_purchases u
        where u.environment = p_environment and u.purchase_id = job.purchase_id and u.resource_type = 'order'),
      'is_subscription', exists (select 1 from private.billing_unclaimed_purchases u
        where u.environment = p_environment and u.purchase_id = job.purchase_id
          and (u.resource_type = 'subscription' or u.resource_id <> u.purchase_id)));
  end loop;
  return null;
end $$;
revoke all on function public.billing_claim_unclaimed_refund(text, uuid) from public, anon, authenticated, service_role;
grant execute on function public.billing_claim_unclaimed_refund(text, uuid) to service_role;

-- Última puerta antes de mover dinero o cancelar. Vuelve a mirar el interruptor,
-- que esta vuelta siga teniendo la compra, y que no sea ya de una cuenta.
create or replace function public.billing_confirm_unclaimed_refund(p_environment text, p_purchase_id text, p_token uuid)
returns boolean
language plpgsql security definer set search_path = '' as $$
declare job private.billing_unclaimed_refunds;
begin
  select * into job from private.billing_unclaimed_refunds r
    where r.environment = p_environment and r.purchase_id = p_purchase_id for update;
  if not found or job.state <> 'refunding' or p_token is null
    or job.lease_token is distinct from p_token or job.lease_until <= now()
    or not exists (select 1 from private.billing_unclaimed_refund_policy p
      where p.environment = p_environment and p.enabled and p.cutoff_at is not null) then
    return false;
  end if;
  if job.money_started_at is null and private.unclaimed_purchase_linked(p_environment, p_purchase_id) then
    update private.billing_unclaimed_refunds r set state = 'linked', finished_at = now(), lease_token = null, lease_until = null
      where r.environment = p_environment and r.purchase_id = p_purchase_id;
    return false;
  end if;
  update private.billing_unclaimed_refunds r
    set money_started_at = coalesce(r.money_started_at, now()), lease_until = now() + interval '2 minutes'
    where r.environment = p_environment and r.purchase_id = p_purchase_id;
  return true;
end $$;
revoke all on function public.billing_confirm_unclaimed_refund(text, text, uuid) from public, anon, authenticated, service_role;
grant execute on function public.billing_confirm_unclaimed_refund(text, text, uuid) to service_role;

-- refunded: Polar confirma todo devuelto y cancelado. pending: falta que lo
-- confirme. retry: falló. owner: no se devuelve sola.
create or replace function public.billing_finish_unclaimed_refund(
  p_environment text, p_purchase_id text, p_token uuid, p_outcome text, p_code text default null
) returns boolean
language plpgsql security definer set search_path = '' as $$
declare job private.billing_unclaimed_refunds;
begin
  if p_outcome is null or p_outcome not in ('refunded', 'pending', 'retry', 'owner')
    or (p_outcome in ('retry', 'owner') and p_code is null) then
    raise exception 'invalid_unclaimed_refund_result' using errcode = '22023';
  end if;
  select * into job from private.billing_unclaimed_refunds r
    where r.environment = p_environment and r.purchase_id = p_purchase_id for update;
  if not found or job.state <> 'refunding' or job.lease_token is distinct from p_token
    or job.lease_until <= now() then return false; end if;
  update private.billing_unclaimed_refunds r set
      state = case p_outcome when 'refunded' then 'refunded' when 'owner' then 'owner' else 'refunding' end,
      finished_at = case when p_outcome in ('refunded', 'owner') then now() end,
      last_code = p_code, lease_token = null, lease_until = null,
      next_attempt_at = now() + make_interval(secs => least(3600, 30 * power(2, least(job.attempt_count - 1, 7)))::integer)
    where r.environment = p_environment and r.purchase_id = p_purchase_id;
  if p_outcome = 'owner' then
    perform public.billing_checkout_incident(p_environment, p_purchase_id, p_code);
  elsif p_outcome in ('pending', 'retry') and job.attempt_count >= 3 then
    perform public.billing_checkout_incident(p_environment, p_purchase_id, 'devolucion_sin_cuenta_atascada');
  end if;
  return true;
end $$;
revoke all on function public.billing_finish_unclaimed_refund(text, text, uuid, text, text) from public, anon, authenticated, service_role;
grant execute on function public.billing_finish_unclaimed_refund(text, text, uuid, text, text) to service_role;

commit;
