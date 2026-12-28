-- Un informe que sigue sin decidir a los 180 días de recibirlo pierde el texto
-- (decisión del 28-dic-2026). Borra lo mismo que la purga de 90 días y deja el
-- registro para contar. La función sigue sin programarse.
begin;
set local lock_timeout = '5s';

create or replace function private.testing_contribution_purge_evidence() returns void
language plpgsql security definer set search_path = '' as $$
declare due uuid[]; late uuid[];
  gone90 constant text := 'Texto borrado a los 90 días';
  gone180 constant text := 'Texto borrado a los 180 días';
begin
  -- Sin decisión fechada antes del día 180 el plazo es ese, también para los
  -- importados sin revisión. Decidido a tiempo, 90 días desde la decisión.
  select coalesce(array_agg(c.id), '{}'),
      coalesce(array_agg(c.id) filter (where clock_timestamp() >= c.created_at + interval '180 days'
        and not coalesce(r.decided_at < c.created_at + interval '180 days', false)), '{}')
    into due, late
    from public.testing_contributions c left join public.testing_contribution_reviews r on r.contribution_id = c.id
    where clock_timestamp() >= least(
      case when r.decided_at < c.created_at + interval '180 days'
        then r.decided_at + interval '90 days' else c.created_at + interval '180 days' end,
      case when c.created_at >= timestamptz '2026-10-19 00:00:00+00'
        and c.created_at < timestamptz '2026-12-01 00:00:00+00'
        then timestamptz '2027-01-31 00:00:00+00' else 'infinity'::timestamptz end);
  delete from public.testing_contribution_attachments where contribution_id = any(due);
  update public.testing_contribution_context set telemetry_summary = null
    where contribution_id = any(due) and telemetry_summary is not null;
  -- Antes que el original: después ya no se sabría qué era copia.
  update public.testing_report_followup f set
      reviewed_title = case when f.reviewed_title = c.title
        then case when c.id = any(late) then gone180 else gone90 end else f.reviewed_title end,
      reviewed_summary = case when f.reviewed_summary = left(c.title,200)
        then case when c.id = any(late) then gone180 else gone90 end else f.reviewed_summary end
    from public.testing_contributions c
    where f.contribution_id = c.id and c.id = any(due) and c.title not in (gone90, gone180)
      and (f.reviewed_title = c.title or f.reviewed_summary = left(c.title,200));
  -- Lo ya borrado conserva su frase.
  update public.testing_contributions set
      title = case when id = any(late) then gone180 else gone90 end,
      body = case when id = any(late) then gone180 else gone90 end
    where id = any(due) and (title not in (gone90, gone180) or body not in (gone90, gone180));
end $$;
revoke all on function private.testing_contribution_purge_evidence() from public,anon,authenticated,service_role,vantare_triage;
commit;
