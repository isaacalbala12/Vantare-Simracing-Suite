-- Un informe y su registro, un solo envío: la variante triage admite además
-- `report`, los mismos datos cerrados que ya llevaba el diagnóstico, y los dos
-- pueden decir el tipo (`kind`: bug o idea). Una raíz, un recibo y una plaza del
-- cupo. Los cuerpos anteriores siguen valiendo igual.
begin;
set local lock_timeout = '5s';

create or replace function private.testing_report_v2_submit(p_account uuid,p_report jsonb)
returns table(report_id uuid,report_state text,idempotent boolean,created_at timestamptz)
language plpgsql security definer set search_path='' as $$
declare
  v_id uuid;
  v_key text;
  v_variant text;
  v_digest text;
  v_metadata jsonb;
  v_existing private.testing_report_v2_keys%rowtype;
  v_fields text[] := array['contract_version','report_id','channel','title','body','consent','idempotency_key','variant'];
begin
  if p_account is null or jsonb_typeof(p_report) is distinct from 'object'
    or octet_length(p_report::text)>98304 then
    raise exception 'testing_report_v2_invalid' using errcode='22023'; end if;
  v_variant := p_report->>'variant';
  if v_variant='triage' then
    v_fields := v_fields||array['context','attachments'];
    if p_report ? 'report' then v_fields := v_fields||array['report']; end if;
    v_metadata := p_report->'report';
  elsif v_variant='diagnostic' then
    v_fields := v_fields||array['context'];
    v_metadata := p_report->'context';
  elsif v_variant is distinct from 'simple' then
    raise exception 'testing_report_v2_invalid' using errcode='22023'; end if;
  if p_report->>'contract_version' is distinct from 'testing.report.v2'
    or not p_report ?& v_fields or p_report - v_fields <> '{}'::jsonb
    or (p_report->>'report_id') !~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
    or p_report->>'channel' not in ('nightly','testers','master')
    or p_report->'consent' is distinct from 'true'::jsonb
    or length(trim(p_report->>'title')) not between 1 and 120
    or length(trim(p_report->>'body')) not between 1 and 1000
    or (p_report->>'idempotency_key') !~ '^draft_[0-9a-f]{64}$'
    or (v_metadata is not null and jsonb_typeof(v_metadata)<>'object')
    or (v_variant='diagnostic' and v_metadata is null)
    or (v_variant='triage' and (jsonb_typeof(p_report->'context') is distinct from 'object'
      or jsonb_typeof(p_report->'attachments') is distinct from 'array')) then
    raise exception 'testing_report_v2_invalid' using errcode='22023'; end if;
  if v_metadata is not null and (
    octet_length(v_metadata::text)>8192
    or v_metadata - array['app_version','os_family','os_version','module','kind'] <> '{}'::jsonb
    or exists(select 1 from jsonb_each(v_metadata) x where jsonb_typeof(x.value)<>'string')
    or v_metadata->>'kind' not in ('bug','idea')) then
    raise exception 'testing_report_v2_invalid' using errcode='22023'; end if;
  if v_variant='triage' and octet_length((p_report->'context')::text)>65536 then
    raise exception 'testing_report_v2_invalid' using errcode='22023'; end if;
  v_id := (p_report->>'report_id')::uuid;
  v_key := p_report->>'idempotency_key';
  v_digest := encode(public.digest(convert_to(p_report::text,'UTF8'),'sha256'),'hex');
  if private.lock_account_write(p_account) then
    raise sqlstate '28000' using message='account_deleted'; end if;
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended(p_account::text||':'||v_key,0));
  select * into v_existing from private.testing_report_v2_keys
    where account_id=p_account and idempotency_key=v_key for update;
  if found then
    if v_existing.payload_digest<>v_digest or v_existing.report_id<>v_id then
      raise exception 'testing_report_v2_conflict' using errcode='23505'; end if;
    return query select c.id,'received'::text,true,c.created_at from public.testing_contributions c
      where c.id=v_id and c.account_id=p_account;
    if not found then raise exception 'testing_report_v2_missing' using errcode='23505'; end if;
    return;
  end if;
  if v_variant='triage' then
    perform private.testing_contribution_submit_v2_for_account(
      p_account,v_id,p_report->>'channel',p_report->>'title',p_report->>'body',
      p_report->'context',p_report->'attachments');
  end if;
  perform private.testing_report_submit_for_account(
    p_account,v_id,p_report->>'channel',p_report->>'title',p_report->>'body',true);
  if v_metadata is not null then
    update public.testing_report_followup set report_metadata=v_metadata
      where contribution_id=v_id;
  end if;
  insert into private.testing_report_v2_keys(account_id,idempotency_key,payload_digest,report_id)
    values(p_account,v_key,v_digest,v_id);
  return query select c.id,'received'::text,false,c.created_at from public.testing_contributions c
    where c.id=v_id and c.account_id=p_account;
end $$;
revoke all on function private.testing_report_v2_submit(uuid,jsonb)
  from public,anon,authenticated,service_role;
commit;
