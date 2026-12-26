-- Erasing a customer, exporting its data, and erasing documents whose
-- retention period is over (ADR 0026).

-- name: LockCustomerInvoices :exec
-- Before the customer's own lock, because every path that needs both takes
-- the invoices first.
select 1 from app.invoices where customer_id = @customer_id order by id for update;

-- name: LockCustomer :one
-- Erased or not, so that a second request can answer the same.
select * from app.customers where id = @id for update;

-- name: DeleteCustomerDrafts :execrows
delete from app.invoices where customer_id = @customer_id and status = 'draft';

-- name: DeleteStoredAnswers :exec
-- Stored answers are JSON and have the ID of everything they show, so the ID
-- of a customer finds the customer and its documents.
delete from app.idempotency_keys
where position(convert_to(@id::text, 'UTF8') in response_body) > 0;

-- name: EraseCustomer :one
-- customers_erased_is_empty fails when a column is missing here.
update app.customers set
  erased_at               = now(),
  name                    = '[erased]',
  external_ref            = null,
  trading_name            = null,
  address_line1           = null,
  address_line2           = null,
  address_line3           = null,
  city                    = null,
  post_code               = null,
  country_subdivision     = null,
  country_code            = null,
  vat_id                  = null,
  legal_registration_id   = null,
  established_in_de       = null,
  default_buyer_reference = null,
  contact_name            = null,
  contact_phone           = null,
  contact_email           = null,
  email                   = null
where id = @id
returning *;

-- name: SummarizeKeptDocuments :one
-- kept_until is 0001-01-01, Go's zero time, when there are none.
select count(*)::int as documents,
       coalesce(max(i.retention_until), '0001-01-01')::date as kept_until,
       (count(*) filter (
         where i.status = 'issued' and i.document_type <> 'credit_note'
           and i.amount_due > (select coalesce(sum(p.amount), 0) from app.payments p where p.invoice_id = i.id)
       ))::int as open_documents
from app.invoices i
where i.customer_id = @customer_id;

-- name: ListErasures :many
-- When each of these customers was erased; the others are left out.
select id, erased_at from app.customers
where id = any((@ids::text[])::uuid[]) and erased_at is not null;

-- name: GetCustomerOrErased :one
select * from app.customers where id = @id;

-- name: ListCustomerDocuments :many
-- Every document, restricted or not, paginated as in ListInvoices.
select * from app.invoices
where customer_id = @customer_id
  and (sqlc.narg(after_created_at)::timestamptz is null
       or (created_at, id) < (sqlc.narg(after_created_at)::timestamptz, sqlc.narg(after_id)::uuid))
order by created_at desc, id desc
limit @row_limit;

-- name: IsPreceding :one
select exists (select 1 from app.invoices where preceding_invoice_id = @id::uuid)::boolean as referenced;

-- name: DeleteDocumentPayments :exec
delete from app.payments where invoice_id = @invoice_id;

-- name: DeleteDocumentFiles :exec
delete from app.invoice_files where invoice_id = @invoice_id;

-- name: DeleteDocumentFileJobs :exec
delete from app.invoice_file_jobs where invoice_id = @invoice_id;

-- name: DeleteDocument :execrows
-- Its lines, tax breakdowns, and parties go with it. A trigger refuses it
-- before the end of the retention period.
delete from app.invoices where id = @id and status <> 'draft';
