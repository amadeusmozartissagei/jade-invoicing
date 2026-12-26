-- Whether each file of an issued document is still being made or has failed
-- (ADR 0019). A job is one file that does not exist yet:
--
--   pending   a message in the kind's queue will make it
--   failed    all attempts are used up; an operator can queue it again
--             (cmd/admin requeue-files)
--
-- The row goes in the transaction that inserts the invoice_files row, so a
-- file is either there or has a job, never both. The cause of a failure is in
-- the server's log, not here: GET /v1/invoices/{id}/files shows this table to
-- clients.

create table app.invoice_file_jobs (
  tenant_id  uuid not null,
  invoice_id uuid not null,
  kind       text not null check (kind in ('pdf', 'xrechnung', 'zugferd', 'validation_report')),
  status     text not null default 'pending' check (status in ('pending', 'failed')),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  primary key (invoice_id, kind),
  foreign key (tenant_id, invoice_id) references app.invoices (tenant_id, id)
);

create trigger invoice_file_jobs_updated_at before update on app.invoice_file_jobs
  for each row execute function app.set_updated_at();

alter table app.invoice_file_jobs enable row level security;
alter table app.invoice_file_jobs force row level security;
create policy tenant_isolation on app.invoice_file_jobs
  using (tenant_id = (select app.current_tenant_id()))
  with check (tenant_id = (select app.current_tenant_id()));

grant select, insert, delete on app.invoice_file_jobs to jade_api;
grant update (status) on app.invoice_file_jobs to jade_api;

-- Documents issued before this table existed: pending when a message still
-- waits, failed when none does, so an operator can queue those.
insert into app.invoice_file_jobs (tenant_id, invoice_id, kind, status)
select i.tenant_id, i.id, 'pdf',
  case when exists (select 1 from pgmq.q_render_pdf q where q.message ->> 'invoice_id' = i.id::text)
    then 'pending' else 'failed' end
from app.invoices i
where i.status <> 'draft'
  and not exists (select 1 from app.invoice_files f where f.invoice_id = i.id and f.kind = 'pdf');
