-- What an operator has to know about before it hurts (ADR 0027).

-- One row for each number that GET /internal/status compares with a limit.
-- It reads tables of all tenants and of Supabase, which jade_api cannot, and
-- shows nothing but these numbers.
create function app.operations_status()
returns table (name text, value bigint)
language plpgsql stable security definer
set search_path = ''
as $$
declare
  queue  text;
  age    bigint;
  oldest bigint := 0;
begin
  -- How long the longest waiting message has been ready to be read. One that
  -- waits for its next try is ready in the future, which is no age.
  for queue in select queue_name from pgmq.meta loop
    execute format('select extract(epoch from now() - min(vt))::bigint from pgmq.%I', 'q_' || queue) into age;
    oldest := greatest(oldest, age);
  end loop;

  return query values
    -- Supabase also counts the server's template databases, about 8 MB each.
    ('database_bytes', pg_catalog.pg_database_size(pg_catalog.current_database())),
    ('storage_bytes', (select coalesce(sum((o.metadata ->> 'size')::bigint), 0)::bigint from storage.objects o)),
    ('queue_age_seconds', oldest),
    ('failed_files', (select count(*) from app.invoice_file_jobs where status = 'failed')),
    -- Given up in the last day. While other deliveries arrive, the receiver
    -- is at fault and not the worker, so there is nothing to do here.
    ('dead_deliveries', (
      select count(*) from app.webhook_deliveries d
      where d.status = 'dead' and d.updated_at > now() - interval '1 day'
        and not exists (
          select 1 from app.webhook_deliveries s
          where s.status = 'succeeded' and s.succeeded_at > now() - interval '1 day'))),
    -- pg_cron jobs whose last finished run failed.
    ('failing_jobs', (
      select count(*) from (
        select distinct on (r.jobid) r.status from cron.job_run_details r
        where r.status in ('succeeded', 'failed')
        order by r.jobid, r.runid desc) last_run
      where last_run.status = 'failed'));
end
$$;

revoke execute on function app.operations_status() from public;
grant execute on function app.operations_status() to jade_api;

-- pg_cron keeps a row for each run forever. The drain runs every ten seconds,
-- so that is 8,640 rows a day in a database of 500 MB (ADR 0003).
select cron.schedule(
  'jade-delete-old-cron-runs',
  '53 3 * * *',
  $$delete from cron.job_run_details where end_time < now() - interval '3 days'$$
);
