-- Vuelve a la purga anterior, que no toca el texto. No toca datos: lo ya
-- borrado no se recupera.
begin;
set local lock_timeout = '5s';
create or replace function private.testing_contribution_purge_evidence() returns void
language plpgsql security definer set search_path = '' as $$
begin
  delete from public.testing_contribution_attachments a using public.testing_contributions c
    left join public.testing_contribution_reviews r on r.contribution_id = c.id
    where a.contribution_id = c.id and clock_timestamp() >= least(
      coalesce(r.decided_at + interval '90 days','infinity'::timestamptz),
      case when c.created_at >= timestamptz '2026-10-19 00:00:00+00'
        and c.created_at < timestamptz '2026-12-01 00:00:00+00'
        then timestamptz '2027-01-31 00:00:00+00' else 'infinity'::timestamptz end);
  update public.testing_contribution_context ctx set telemetry_summary = null
    from public.testing_contributions c left join public.testing_contribution_reviews r on r.contribution_id = c.id
    where ctx.contribution_id = c.id and ctx.telemetry_summary is not null and clock_timestamp() >= least(
      coalesce(r.decided_at + interval '90 days','infinity'::timestamptz),
      case when c.created_at >= timestamptz '2026-10-19 00:00:00+00'
        and c.created_at < timestamptz '2026-12-01 00:00:00+00'
        then timestamptz '2027-01-31 00:00:00+00' else 'infinity'::timestamptz end);
end $$;
revoke all on function private.testing_contribution_purge_evidence() from public,anon,authenticated,service_role,vantare_triage;
commit;
