-- name: GetInvoiceFile :one
select * from app.invoice_files where invoice_id = @invoice_id and kind = @kind;

-- name: InsertInvoiceFile :execrows
-- A render that runs twice keeps the first row (ADR 0017, D2); the rows are
-- insert-only.
insert into app.invoice_files (tenant_id, invoice_id, kind, storage_path, content_type, byte_size, sha256, generator_checked_with)
values (app.current_tenant_id(), @invoice_id, @kind, @storage_path, @content_type, @byte_size, @sha256, @generator_checked_with)
on conflict (invoice_id, kind) do nothing;

-- name: ListInvoiceFiles :many
select * from app.invoice_files where invoice_id = any((@invoice_ids::text[])::uuid[]) order by invoice_id, kind;

-- name: InsertInvoiceFileJob :exec
-- One row for each file a document will have, from issue until the file
-- exists (ADR 0019).
insert into app.invoice_file_jobs (tenant_id, invoice_id, kind)
values (app.current_tenant_id(), @invoice_id, @kind);

-- name: DeleteInvoiceFileJob :exec
delete from app.invoice_file_jobs where invoice_id = @invoice_id and kind = @kind;

-- name: FailInvoiceFile :exec
-- Inserts the job when there is none: a document issued by the version before
-- the table existed has only its message. A file that exists cannot fail.
insert into app.invoice_file_jobs (tenant_id, invoice_id, kind, status)
select i.tenant_id, i.id, @kind::text, 'failed'
from app.invoices i
where i.id = @invoice_id
  and not exists (select 1 from app.invoice_files f where f.invoice_id = i.id and f.kind = @kind::text)
on conflict (invoice_id, kind) do update set status = 'failed';

-- name: ListInvoiceFileStatuses :many
-- A file that exists is ready, whatever its job says.
select f.kind, 'ready'::text as status
from app.invoice_files f
where f.invoice_id = @invoice_id
union all
select j.kind, j.status
from app.invoice_file_jobs j
where j.invoice_id = @invoice_id
  and not exists (select 1 from app.invoice_files f where f.invoice_id = j.invoice_id and f.kind = j.kind)
order by kind;
