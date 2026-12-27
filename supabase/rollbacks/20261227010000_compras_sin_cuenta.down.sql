-- Quita las funciones. Las compras apuntadas y quién las asignó son el rastro de
-- un cobro: las tablas solo se borran si están vacías. Las asignaciones hechas
-- siguen valiendo, porque viven en billing_checkout_bindings.
-- Antes hay que volver a poner las funciones Edge anteriores.
begin;
drop function if exists public.billing_assign_unclaimed_purchase(text, text, uuid, text, text, text[]);
drop function if exists public.billing_list_unclaimed_purchases(text, text);
drop function if exists public.billing_note_unclaimed_purchase(text, text, text, text, text, text, text, bigint, text, boolean, timestamptz);
do $$ begin
  if to_regclass('private.billing_unclaimed_assignments') is not null
    and not exists (select 1 from private.billing_unclaimed_assignments)
    and not exists (select 1 from private.billing_unclaimed_purchases) then
    drop table private.billing_unclaimed_assignments;
    drop table private.billing_unclaimed_purchases;
  end if;
end $$;
commit;
