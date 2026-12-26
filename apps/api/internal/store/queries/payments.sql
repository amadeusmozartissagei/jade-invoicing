-- Payments (data-model.md, "Payments"; ADR 0025). Rows are never changed;
-- "paid" is derived from their sum (SumPayments in invoices.sql).

-- name: InsertPayment :one
-- The caller holds the lock on the invoice.
insert into app.payments (tenant_id, invoice_id, amount, paid_on, method, external_ref)
values (app.current_tenant_id(), @invoice_id, @amount, @paid_on, @method, @external_ref)
returning *;

-- name: ListPayments :many
select * from app.payments where invoice_id = any((@invoice_ids::text[])::uuid[]) order by invoice_id, created_at, id;
