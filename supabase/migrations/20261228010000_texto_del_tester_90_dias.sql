-- Lo que escribe el tester se borra a los 90 días, como los adjuntos y el
-- resumen (decisión del 28-dic-2026). Las columnas exigen texto y el Hub
-- instalado rechaza un título vacío: queda una frase fija, que también
-- sustituye a la copia del título que hace «arreglado» desde el panel.
-- La función sigue sin programarse.
begin;
set local lock_timeout = '5s';

create or replace function private.testing_contribution_purge_evidence() returns void
language plpgsql security definer set search_path = '' as $$
declare due uuid[]; gone constant text := 'Texto borrado a los 90 días';
begin
  select coalesce(array_agg(c.id), '{}') into due
    from public.testing_contributions c left join public.testing_contribution_reviews r on r.contribution_id = c.id
    where clock_timestamp() >= least(
      coalesce(r.decided_at + interval '90 days','infinity'::timestamptz),
      case when c.created_at >= timestamptz '2026-10-19 00:00:00+00'
        and c.created_at < timestamptz '2026-12-01 00:00:00+00'
        then timestamptz '2027-01-31 00:00:00+00' else 'infinity'::timestamptz end);
  delete from public.testing_contribution_attachments where contribution_id = any(due);
  update public.testing_contribution_context set telemetry_summary = null
    where contribution_id = any(due) and telemetry_summary is not null;
  -- Antes que el original: después ya no se sabría qué era copia.
  update public.testing_report_followup f set
      reviewed_title = case when f.reviewed_title = c.title then gone else f.reviewed_title end,
      reviewed_summary = case when f.reviewed_summary = left(c.title,200) then gone else f.reviewed_summary end
    from public.testing_contributions c
    where f.contribution_id = c.id and c.id = any(due) and c.title <> gone
      and (f.reviewed_title = c.title or f.reviewed_summary = left(c.title,200));
  update public.testing_contributions set title = gone, body = gone
    where id = any(due) and (title <> gone or body <> gone);
end $$;
revoke all on function private.testing_contribution_purge_evidence() from public,anon,authenticated,service_role,vantare_triage;
commit;
