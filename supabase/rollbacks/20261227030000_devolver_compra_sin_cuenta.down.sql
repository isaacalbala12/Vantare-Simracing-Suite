-- Apaga y quita la devolución automática de compras sin cuenta. Antes hay que
-- volver a poner la función billing-reconcile anterior. Lo ya devuelto en Polar
-- no se deshace, y su rastro solo se borra si está vacío.
begin;
drop function if exists public.billing_finish_unclaimed_refund(text, text, uuid, text, text);
drop function if exists public.billing_confirm_unclaimed_refund(text, text, uuid);
drop function if exists public.billing_claim_unclaimed_refund(text, uuid);
drop function if exists private.unclaimed_purchase_linked(text, text);
drop table if exists private.billing_unclaimed_refund_policy;
do $$ begin
  if to_regclass('private.billing_unclaimed_refunds') is not null
    and not exists (select 1 from private.billing_unclaimed_refunds) then
    drop table private.billing_unclaimed_refunds;
  end if;
end $$;
commit;
