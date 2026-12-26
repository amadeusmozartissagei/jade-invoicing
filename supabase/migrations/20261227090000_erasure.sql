-- Erasing customers, and issued documents whose retention period is over
-- (ADR 0026).

-- ---------- customers ----------

-- An erased customer keeps its row, because issued documents refer to it, but
-- none of its data. Those documents are restricted from erased_at on.
alter table app.customers add column erased_at timestamptz;

-- The name cannot be null, so an erased row has a fixed one.
alter table app.customers add constraint customers_erased_is_empty check (
  erased_at is null
  or (
    name = '[erased]'
    and num_nonnulls(
      external_ref, trading_name, address_line1, address_line2, address_line3, city, post_code,
      country_subdivision, country_code, vat_id, legal_registration_id, established_in_de,
      default_buyer_reference, contact_name, contact_phone, contact_email, email
    ) = 0
  )
);

-- ---------- end of retention ----------

-- retention_until is the last day a document must be kept, in the tenant's
-- time zone. False when either is unknown.
create function app.retention_over(tenant uuid, retention_until date)
returns boolean
language sql stable
set search_path = ''
as $$
  select coalesce(
    (select (now() at time zone t.timezone)::date > retention_over.retention_until
     from app.tenants t where t.id = retention_over.tenant),
    false)
$$;

-- As before (20261102120200_app_invariants.sql), except that an issued
-- document can be deleted once its retention period is over.
create or replace function app.guard_invoice()
returns trigger
language plpgsql
set search_path = ''
as $$
declare
  -- Columns an issued document may change on its way to voided or corrected.
  transition_columns constant text[] := array['status', 'voided_at', 'void_reason', 'corrected_at', 'updated_at'];
begin
  if tg_op = 'DELETE' then
    if old.status <> 'draft' and not app.retention_over(old.tenant_id, old.retention_until) then
      raise exception 'invoice % is %; it can only be deleted after %', old.id, old.status, old.retention_until
        using errcode = 'JD001';
    end if;
    return old;
  end if;

  if new.id <> old.id or new.tenant_id <> old.tenant_id or new.document_type <> old.document_type
     or new.preceding_invoice_id is distinct from old.preceding_invoice_id
     or new.jurisdiction <> old.jurisdiction or new.currency <> old.currency
     or new.created_at <> old.created_at then
    raise exception 'invoice %: id, tenant, document type, preceding invoice, jurisdiction, currency, and created_at never change', old.id
      using errcode = 'JD001';
  end if;

  case old.status
    when 'draft' then
      if new.status not in ('draft', 'issued') then
        raise exception 'invoice % is a draft; it can only be issued, not %', old.id, new.status
          using errcode = 'JD001';
      end if;
    when 'issued' then
      if new.status not in ('voided', 'corrected') then
        raise exception 'invoice % is issued; it can only become voided or corrected', old.id
          using errcode = 'JD001';
      end if;
      if (pg_catalog.to_jsonb(new) - transition_columns) <> (pg_catalog.to_jsonb(old) - transition_columns) then
        raise exception 'invoice % is issued; only its status can change', old.id
          using errcode = 'JD001';
      end if;
    else
      raise exception 'invoice % is %; it cannot change', old.id, old.status
        using errcode = 'JD001';
  end case;
  return new;
end
$$;

-- Payments and files are still insert-only until their document's retention
-- period is over. Then they can be deleted, and only that.
create function app.guard_kept_row()
returns trigger
language plpgsql
set search_path = ''
as $$
begin
  if not exists (
    select 1 from app.invoices i
    where i.id = old.invoice_id and app.retention_over(i.tenant_id, i.retention_until)
  ) then
    raise exception '%: invoice % must still be kept', tg_table_name, old.invoice_id
      using errcode = 'JD001';
  end if;
  return old;
end
$$;

drop trigger invoice_files_insert_only on app.invoice_files;
create trigger invoice_files_insert_only before update or truncate on app.invoice_files
  for each statement execute function app.reject_change();
create trigger invoice_files_kept before delete on app.invoice_files
  for each row execute function app.guard_kept_row();

drop trigger payments_insert_only on app.payments;
create trigger payments_insert_only before update or truncate on app.payments
  for each statement execute function app.reject_change();
create trigger payments_kept before delete on app.payments
  for each row execute function app.guard_kept_row();

grant delete on app.invoice_files, app.payments to jade_api;

-- The triggers run as the caller, so jade_api needs retention_over itself.
revoke execute on function app.retention_over(uuid, date), app.guard_kept_row() from public;
grant execute on function app.retention_over(uuid, date) to jade_api;
