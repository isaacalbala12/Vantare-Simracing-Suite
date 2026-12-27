-- Quita el correo a quien pagó sin cuenta. Antes hay que volver a poner la
-- función billing-reconcile anterior. La tabla dice a quién ya se escribió:
-- solo se borra si está vacía.
begin;
drop function if exists public.billing_finish_unclaimed_mail(text, text, uuid, text);
drop function if exists public.billing_claim_unclaimed_mail(text, uuid);
do $$ begin
  if to_regclass('private.billing_unclaimed_mails') is not null
    and not exists (select 1 from private.billing_unclaimed_mails) then
    drop table private.billing_unclaimed_mails;
  end if;
end $$;
commit;
