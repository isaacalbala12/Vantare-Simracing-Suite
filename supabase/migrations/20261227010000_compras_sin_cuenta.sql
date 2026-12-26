-- #1506: compras pagadas en Polar sin pasar por Vantare y, por tanto, sin cuenta.
-- Se guardan, avisan al dueño y solo él las asigna. Todo son objetos nuevos y
-- solo depende del esquema que ya está en producción (hasta 20261024182517).
begin;

-- Una fila por pedido o suscripción de Polar. purchase_id los agrupa: el de la
-- suscripción si la hay, así el primer pago y sus renovaciones son una compra.
-- Sin correo, nombre ni cuenta: la cuenta vive en billing_checkout_bindings.
create table private.billing_unclaimed_purchases (
  environment text not null check (environment in ('sandbox', 'production')),
  resource_type text not null check (resource_type in ('order', 'subscription')),
  resource_id text not null check (length(resource_id) between 1 and 200),
  purchase_id text not null check (length(purchase_id) between 1 and 128),
  checkout_id text check (length(checkout_id) between 1 and 200),
  customer_id text check (length(customer_id) between 1 and 200),
  product_id text check (length(product_id) between 1 and 200),
  net_amount bigint check (net_amount >= 0),
  currency text check (currency ~ '^[a-z]{3}$'),
  -- Falso si ya no hay nada que resolver: devuelto, sin cobro o terminado.
  needs_action boolean not null,
  remote_modified_at timestamptz not null,
  first_seen_at timestamptz not null default now(),
  last_seen_at timestamptz not null default now(),
  primary key (environment, resource_type, resource_id)
);
create index billing_unclaimed_purchases_purchase
  on private.billing_unclaimed_purchases(environment, purchase_id);
alter table private.billing_unclaimed_purchases enable row level security;
revoke all on table private.billing_unclaimed_purchases from public, anon, authenticated, service_role;

-- Quién asignó cada compra y con qué pruebas. Una compra se asigna una vez.
create table private.billing_unclaimed_assignments (
  environment text not null check (environment in ('sandbox', 'production')),
  purchase_id text not null,
  checkout_id text not null,
  actor text not null check (actor ~ '^[a-z0-9_-]{3,64}$'),
  proofs text[] not null check (cardinality(proofs) between 1 and 10),
  assigned_at timestamptz not null default now(),
  primary key (environment, purchase_id)
);
alter table private.billing_unclaimed_assignments enable row level security;
revoke all on table private.billing_unclaimed_assignments from public, anon, authenticated, service_role;

-- Apunta lo que dice Polar y avisa una vez por compra mientras quede algo por
-- resolver. El aviso usa el buzón de siempre, que lo repite pasados 30 días.
create or replace function public.billing_note_unclaimed_purchase(
  p_environment text, p_resource_type text, p_resource_id text, p_purchase_id text,
  p_checkout_id text, p_customer_id text, p_product_id text,
  p_net_amount bigint, p_currency text, p_needs_action boolean, p_modified_at timestamptz
) returns void
language plpgsql security definer set search_path = '' as $$
begin
  insert into private.billing_unclaimed_purchases as u (
    environment, resource_type, resource_id, purchase_id, checkout_id, customer_id,
    product_id, net_amount, currency, needs_action, remote_modified_at
  ) values (
    p_environment, p_resource_type, p_resource_id, p_purchase_id, p_checkout_id, p_customer_id,
    p_product_id, p_net_amount, p_currency, p_needs_action, p_modified_at
  )
  on conflict (environment, resource_type, resource_id) do update set
    last_seen_at = now(),
    checkout_id = coalesce(u.checkout_id, excluded.checkout_id),
    customer_id = coalesce(u.customer_id, excluded.customer_id),
    -- Un aviso atrasado no reabre ni cierra lo que otro más nuevo ya dijo.
    needs_action = case when excluded.remote_modified_at >= u.remote_modified_at
      then excluded.needs_action else u.needs_action end,
    remote_modified_at = greatest(u.remote_modified_at, excluded.remote_modified_at);

  if exists (select 1 from private.billing_unclaimed_purchases u
      where u.environment = p_environment and u.purchase_id = p_purchase_id and u.needs_action)
    and not exists (select 1 from private.billing_unclaimed_assignments a
      where a.environment = p_environment and a.purchase_id = p_purchase_id) then
    perform public.billing_checkout_incident(p_environment, p_purchase_id, 'compra_sin_cuenta');
  end if;
end $$;
revoke all on function public.billing_note_unclaimed_purchase(text, text, text, text, text, text, text, bigint, text, boolean, timestamptz)
  from public, anon, authenticated, service_role;
grant execute on function public.billing_note_unclaimed_purchase(text, text, text, text, text, text, text, bigint, text, boolean, timestamptz)
  to service_role;

-- Lo que ve el dueño. Con p_purchase_id, solo esa compra, aunque esté resuelta.
create or replace function public.billing_list_unclaimed_purchases(
  p_environment text, p_purchase_id text default null
) returns jsonb
language sql stable security definer set search_path = '' as $$
  select coalesce(jsonb_agg(to_jsonb(p) order by p.first_seen_at), '[]'::jsonb) from (
    select u.purchase_id,
      array_agg(u.resource_id order by u.first_seen_at) filter (where u.resource_type = 'order') as order_ids,
      max(u.resource_id) filter (where u.resource_type = 'subscription') as subscription_id,
      array_agg(distinct u.checkout_id) filter (where u.checkout_id is not null) as checkout_ids,
      array_agg(distinct u.customer_id) filter (where u.customer_id is not null) as customer_ids,
      array_agg(distinct u.product_id) filter (where u.product_id is not null) as product_ids,
      sum(u.net_amount) as net_amount, max(u.currency) as currency,
      min(u.first_seen_at) as first_seen_at, bool_or(u.needs_action) as needs_action,
      (select a.assigned_at from private.billing_unclaimed_assignments a
        where a.environment = p_environment and a.purchase_id = u.purchase_id) as assigned_at,
      -- Para casar la compra con la referencia del correo.
      (select n.id from private.billing_owner_notices n
        where n.environment = p_environment and n.kind = 'checkout_review'
          and n.correlation_hash = encode(sha256(convert_to(u.purchase_id || ':compra_sin_cuenta', 'UTF8')), 'hex')) as notice_id
    from private.billing_unclaimed_purchases u
    where u.environment = p_environment and (p_purchase_id is null or u.purchase_id = p_purchase_id)
    group by u.purchase_id
  ) p
  where p_purchase_id is not null or (p.needs_action and p.assigned_at is null)
$$;
revoke all on function public.billing_list_unclaimed_purchases(text, text) from public, anon, authenticated, service_role;
grant execute on function public.billing_list_unclaimed_purchases(text, text) to service_role;

-- Une la compra a una cuenta. Es definitivo: la barrera de cuentas impide
-- moverla después. Qué pruebas hacen falta lo decide el guion del dueño
-- (functions/_shared/unclaimed-purchase-proofs.ts); aquí solo quedan anotadas.
create or replace function public.billing_assign_unclaimed_purchase(
  p_environment text, p_purchase_id text, p_account uuid, p_checkout_key text,
  p_actor text, p_proofs text[]
) returns text
language plpgsql security definer set search_path = '' as $$
declare checkouts text[]; customers text[]; pending boolean; owner uuid;
begin
  if p_environment is null or p_environment not in ('sandbox', 'production')
    or p_purchase_id is null or p_account is null or p_checkout_key is null
    or coalesce(cardinality(p_proofs), 0) = 0 then
    raise exception 'unclaimed_assignment_invalid' using errcode = '22023';
  end if;
  -- Cuenta antes que filas, como el resto: el borrado y otra asignación a la
  -- misma cuenta esperan aquí.
  if private.lock_account_write(p_account) then return 'account_deleted'; end if;
  if not exists (select 1 from public.account_identities i where i.account_id = p_account) then
    return 'account_not_found';
  end if;
  if exists (select 1 from private.admin_account_blocks b where b.account_id = p_account and b.blocked) then
    return 'account_blocked';
  end if;

  -- Y aquí espera otra asignación de la misma compra a una cuenta distinta.
  perform 1 from private.billing_unclaimed_purchases u
    where u.environment = p_environment and u.purchase_id = p_purchase_id
    order by u.resource_type, u.resource_id for update;
  if not found then return 'purchase_not_found'; end if;
  select array_agg(distinct u.checkout_id) filter (where u.checkout_id is not null),
      array_agg(distinct u.customer_id) filter (where u.customer_id is not null),
      bool_or(u.needs_action)
    into checkouts, customers, pending
    from private.billing_unclaimed_purchases u
    where u.environment = p_environment and u.purchase_id = p_purchase_id;
  if coalesce(cardinality(checkouts), 0) = 0 then return 'purchase_without_checkout'; end if;
  if cardinality(checkouts) > 1 or coalesce(cardinality(customers), 0) <> 1 then
    return 'purchase_inconsistent';
  end if;

  select b.user_id into owner from public.billing_checkout_bindings b
    where b.environment = p_environment and b.provider_checkout_id = checkouts[1];
  if owner = p_account then return 'already_assigned'; end if;
  if owner is not null then return 'assigned_to_other_account'; end if;
  if not pending then return 'purchase_closed'; end if;
  -- Un pago abierto desde Vantare tiene su propio circuito de recuperación.
  if exists (select 1 from public.billing_checkout_attempts t where t.environment = p_environment
      and checkouts[1] in (t.provider_checkout_id, t.recovery_checkout_id::text)) then
    return 'vantare_checkout';
  end if;
  if exists (select 1 from public.billing_customers c where c.provider = 'polar'
      and c.environment = p_environment and c.provider_customer_id = customers[1]
      and c.user_id <> p_account) then
    return 'customer_of_other_account';
  end if;
  if exists (select 1 from public.billing_customers c where c.provider = 'polar'
      and c.environment = p_environment and c.user_id = p_account
      and c.provider_customer_id <> customers[1]) then
    return 'account_has_other_customer';
  end if;

  insert into public.billing_checkout_bindings(
    environment, provider_checkout_id, user_id, attempt_id, checkout_key, catalog_version
  ) values (p_environment, checkouts[1], p_account, gen_random_uuid(), p_checkout_key, 'asignada_a_mano');
  insert into public.billing_customers(user_id, provider, provider_customer_id, environment)
    values (p_account, 'polar', customers[1], p_environment)
    on conflict (user_id, provider, environment) do nothing;
  insert into private.billing_unclaimed_assignments(environment, purchase_id, checkout_id, actor, proofs)
    values (p_environment, p_purchase_id, checkouts[1], p_actor, p_proofs);
  return 'assigned';
end $$;
revoke all on function public.billing_assign_unclaimed_purchase(text, text, uuid, text, text, text[])
  from public, anon, authenticated, service_role;
grant execute on function public.billing_assign_unclaimed_purchase(text, text, uuid, text, text, text[]) to service_role;

commit;
