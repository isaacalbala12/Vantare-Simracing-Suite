-- #1506: un solo correo a quien pagó sin cuenta, cuando su compra ya está
-- devuelta y cancelada. Aquí no se guarda su dirección: se lee de Polar al enviar.
begin;

create table private.billing_unclaimed_mails (
  environment text not null check (environment in ('sandbox', 'production')),
  purchase_id text not null check (length(purchase_id) between 1 and 128),
  -- El proveedor reconoce esta clave y no lo envía dos veces (dura 30 minutos).
  idempotency_key uuid not null default gen_random_uuid() unique,
  -- uncertain: pudo salir y no se sabe; no se repite. undeliverable: no se pudo.
  state text not null default 'pending' check (state in ('pending', 'sent', 'uncertain', 'undeliverable')),
  -- Primer envío del que no se sabe cómo acabó.
  unsure_since timestamptz,
  attempt_count integer not null default 0,
  attempt_at timestamptz,
  next_attempt_at timestamptz not null default now(),
  lease_token uuid,
  lease_until timestamptz,
  finished_at timestamptz,
  created_at timestamptz not null default now(),
  primary key (environment, purchase_id)
);
alter table private.billing_unclaimed_mails enable row level security;
revoke all on table private.billing_unclaimed_mails from public, anon, authenticated, service_role;

-- Entrega un correo a una sola vuelta. Mismo interruptor que la devolución.
create or replace function public.billing_claim_unclaimed_mail(p_environment text, p_token uuid)
returns jsonb
language plpgsql security definer set search_path = '' as $$
declare mail private.billing_unclaimed_mails; candidate record;
begin
  if p_environment is null or p_environment not in ('sandbox', 'production') or p_token is null then
    raise exception 'invalid_unclaimed_mail_claim' using errcode = '22023';
  end if;
  if not exists (select 1 from private.billing_unclaimed_refund_policy p
      where p.environment = p_environment and p.enabled and p.cutoff_at is not null) then return null; end if;

  for candidate in
    select r.purchase_id from private.billing_unclaimed_refunds r
    left join private.billing_unclaimed_mails m
      on m.environment = r.environment and m.purchase_id = r.purchase_id
    -- Solo si la devolvimos o cancelamos nosotros, no si ya lo estaba.
    where r.environment = p_environment and r.state = 'refunded' and r.money_started_at is not null
      and (m.purchase_id is null or (m.state = 'pending' and m.next_attempt_at <= now()
        and (m.lease_until is null or m.lease_until <= now())))
    order by r.finished_at, r.purchase_id
    limit 20
  loop
    insert into private.billing_unclaimed_mails(environment, purchase_id)
      values (p_environment, candidate.purchase_id) on conflict do nothing;
    select * into mail from private.billing_unclaimed_mails m
      where m.environment = p_environment and m.purchase_id = candidate.purchase_id
      for update skip locked;
    continue when not found or mail.state <> 'pending' or mail.next_attempt_at > now() or mail.lease_until > now();
    -- Pasada la memoria del proveedor, repetir podría ser un segundo correo.
    if mail.unsure_since < now() - interval '25 minutes' then
      update private.billing_unclaimed_mails m set state = 'uncertain', finished_at = now(), lease_token = null, lease_until = null
        where m.environment = p_environment and m.purchase_id = candidate.purchase_id;
      perform public.billing_checkout_incident(p_environment, candidate.purchase_id, 'correo_devolucion_sin_confirmar');
      continue;
    end if;
    update private.billing_unclaimed_mails m set attempt_count = m.attempt_count + 1, attempt_at = now(),
        unsure_since = coalesce(m.unsure_since, now()),
        lease_token = p_token, lease_until = now() + interval '2 minutes'
      where m.environment = p_environment and m.purchase_id = candidate.purchase_id
      returning * into mail;
    return jsonb_build_object('purchase_id', mail.purchase_id, 'idempotency_key', mail.idempotency_key,
      'is_subscription', exists (select 1 from private.billing_unclaimed_purchases u
        where u.environment = p_environment and u.purchase_id = mail.purchase_id
          and (u.resource_type = 'subscription' or u.resource_id <> u.purchase_id)));
  end loop;
  return null;
end $$;
revoke all on function public.billing_claim_unclaimed_mail(text, uuid) from public, anon, authenticated, service_role;
grant execute on function public.billing_claim_unclaimed_mail(text, uuid) to service_role;

-- sent: aceptado. rejected: seguro que no salió. unknown: no se sabe.
-- undeliverable: la compra no tiene dirección a la que escribir.
create or replace function public.billing_finish_unclaimed_mail(
  p_environment text, p_purchase_id text, p_token uuid, p_outcome text
) returns boolean
language plpgsql security definer set search_path = '' as $$
declare mail private.billing_unclaimed_mails; lost boolean;
begin
  if p_outcome is null or p_outcome not in ('sent', 'rejected', 'unknown', 'undeliverable') then
    raise exception 'invalid_unclaimed_mail_result' using errcode = '22023';
  end if;
  select * into mail from private.billing_unclaimed_mails m
    where m.environment = p_environment and m.purchase_id = p_purchase_id for update;
  if not found or mail.state <> 'pending' or p_token is null
    or mail.lease_token is distinct from p_token then return false; end if;
  lost := p_outcome = 'undeliverable'
    or (p_outcome = 'rejected' and mail.created_at < now() - interval '7 days');
  update private.billing_unclaimed_mails m set
      state = case when p_outcome = 'sent' then 'sent' when lost then 'undeliverable' else 'pending' end,
      finished_at = case when p_outcome = 'sent' or lost then now() end,
      -- La duda solo se borra si era de este mismo intento.
      unsure_since = case when p_outcome = 'rejected' and mail.unsure_since = mail.attempt_at then null else mail.unsure_since end,
      next_attempt_at = now() + make_interval(secs => case when p_outcome = 'unknown' then 60
        else least(3600, 30 * power(2, least(mail.attempt_count - 1, 7)))::integer end),
      lease_token = null, lease_until = null
    where m.environment = p_environment and m.purchase_id = p_purchase_id;
  if lost or (p_outcome = 'rejected' and mail.attempt_count >= 3) then
    perform public.billing_checkout_incident(p_environment, p_purchase_id, 'correo_devolucion_no_enviado');
  end if;
  return true;
end $$;
revoke all on function public.billing_finish_unclaimed_mail(text, text, uuid, text) from public, anon, authenticated, service_role;
grant execute on function public.billing_finish_unclaimed_mail(text, text, uuid, text) to service_role;

commit;
