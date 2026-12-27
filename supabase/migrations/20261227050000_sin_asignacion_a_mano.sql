-- #1506: nadie asigna una compra a mano. Se quita esa función y su rastro, y
-- queda la lista de lectura, con el total cobrado y cómo va la devolución.
begin;

-- En producción nunca se usó. Si hubiera algo, se para sin borrar nada.
do $$ begin
  if exists (select 1 from private.billing_unclaimed_assignments a where a.environment = 'production') then
    raise exception 'unclaimed_assignments_in_production';
  end if;
end $$;
drop function public.billing_assign_unclaimed_purchase(text, text, uuid, text, text, text[]);

alter table private.billing_unclaimed_purchases add column total_amount bigint check (total_amount >= 0);
revoke all on table private.billing_unclaimed_purchases from public, anon, authenticated, service_role;

-- Igual que antes, más el total. Quien aún no lo mande sigue funcionando.
drop function public.billing_note_unclaimed_purchase(text, text, text, text, text, text, text, bigint, text, boolean, timestamptz);
create or replace function public.billing_note_unclaimed_purchase(
  p_environment text, p_resource_type text, p_resource_id text, p_purchase_id text,
  p_checkout_id text, p_customer_id text, p_product_id text,
  p_net_amount bigint, p_currency text, p_needs_action boolean, p_modified_at timestamptz,
  p_total_amount bigint default null
) returns void
language plpgsql security definer set search_path = '' as $$
begin
  insert into private.billing_unclaimed_purchases as u (
    environment, resource_type, resource_id, purchase_id, checkout_id, customer_id,
    product_id, net_amount, currency, needs_action, remote_modified_at, total_amount
  ) values (
    p_environment, p_resource_type, p_resource_id, p_purchase_id, p_checkout_id, p_customer_id,
    p_product_id, p_net_amount, p_currency, p_needs_action, p_modified_at, p_total_amount
  )
  on conflict (environment, resource_type, resource_id) do update set
    last_seen_at = now(),
    total_amount = coalesce(u.total_amount, excluded.total_amount),
    checkout_id = coalesce(u.checkout_id, excluded.checkout_id),
    customer_id = coalesce(u.customer_id, excluded.customer_id),
    -- Un aviso atrasado no reabre ni cierra lo que otro más nuevo ya dijo.
    needs_action = case when excluded.remote_modified_at >= u.remote_modified_at
      then excluded.needs_action else u.needs_action end,
    remote_modified_at = greatest(u.remote_modified_at, excluded.remote_modified_at);

  if exists (select 1 from private.billing_unclaimed_purchases u
      where u.environment = p_environment and u.purchase_id = p_purchase_id and u.needs_action)
    and not private.unclaimed_purchase_linked(p_environment, p_purchase_id) then
    perform public.billing_checkout_incident(p_environment, p_purchase_id, 'compra_sin_cuenta');
  end if;
end $$;
revoke all on function public.billing_note_unclaimed_purchase(text, text, text, text, text, text, text, bigint, text, boolean, timestamptz, bigint)
  from public, anon, authenticated, service_role;
grant execute on function public.billing_note_unclaimed_purchase(text, text, text, text, text, text, text, bigint, text, boolean, timestamptz, bigint)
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
      sum(u.net_amount) as net_amount,
      -- Lo cobrado, con impuestos. Vacío si de algún cobro no se sabe.
      case when count(*) filter (where u.resource_type = 'order' and u.total_amount is null) = 0
        then sum(u.total_amount) end as total_amount, max(u.currency) as currency,
      min(u.first_seen_at) as first_seen_at, bool_or(u.needs_action) as needs_action,
      (select r.state from private.billing_unclaimed_refunds r
        where r.environment = p_environment and r.purchase_id = u.purchase_id) as refund_state,
      (select r.last_code from private.billing_unclaimed_refunds r
        where r.environment = p_environment and r.purchase_id = u.purchase_id) as refund_code,
      private.unclaimed_purchase_linked(p_environment, u.purchase_id) as linked,
      -- Para casar la compra con la referencia del correo.
      (select n.id from private.billing_owner_notices n
        where n.environment = p_environment and n.kind = 'checkout_review'
          and n.correlation_hash = encode(sha256(convert_to(u.purchase_id || ':compra_sin_cuenta', 'UTF8')), 'hex')) as notice_id
    from private.billing_unclaimed_purchases u
    where u.environment = p_environment and (p_purchase_id is null or u.purchase_id = p_purchase_id)
    group by u.purchase_id
  ) p
  where p_purchase_id is not null or (p.needs_action and not p.linked)
$$;
revoke all on function public.billing_list_unclaimed_purchases(text, text) from public, anon, authenticated, service_role;
grant execute on function public.billing_list_unclaimed_purchases(text, text) to service_role;

drop table private.billing_unclaimed_assignments;

commit;
