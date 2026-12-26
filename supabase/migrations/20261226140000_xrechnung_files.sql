-- The XRechnung file next to the PDF of a German document (ADR 0020).
--
-- Everything here is additive: the version of the API that runs when this is
-- pushed keeps working with it.

-- ---------- 1. where the buyer receives invoices ----------

-- An XRechnung names the buyer's electronic address (BT-49). It is the
-- customer's email at the time of issue, frozen like the other fields of the
-- parties. Documents issued before this column have none.
alter table app.invoice_parties add column email text;

-- ---------- 2. what the generator was checked with ----------

-- The validators, with their versions, that the generator of this file passes
-- in CI. They checked the generator's samples, not this file, and an empty
-- list means nothing was recorded. The file itself is identified by sha256.
alter table app.invoice_files add column generator_checked_with text[] not null default '{}';

-- ---------- 3. bucket ----------

update storage.buckets
set allowed_mime_types = array['application/pdf', 'application/xml']
where id = 'invoice-files';

-- ---------- 4. queue ----------

-- A queue of its own, so that a PDF that cannot be rendered never holds up
-- the XML, and the other way round. Same rights as render_pdf.
select pgmq.create('write_xrechnung');

grant select, insert, update, delete on pgmq.q_write_xrechnung to jade_api;
grant select, insert on pgmq.a_write_xrechnung to jade_api;

-- The schedule asks for a drain when either queue has work. Only the first
-- condition changed (20261123120000).
create or replace function app.request_queue_drain() returns bigint
language plpgsql
set search_path = ''
as $$
declare
  drain_url   text;
  drain_token text;
begin
  -- Only queues the drain endpoint handles; the webhook dispatcher adds
  -- webhook_deliveries here.
  if not exists (select 1 from pgmq.q_render_pdf where vt <= now())
    and not exists (select 1 from pgmq.q_write_xrechnung where vt <= now()) then
    return null;
  end if;
  select decrypted_secret into drain_url from vault.decrypted_secrets where name = 'drain_url';
  select decrypted_secret into drain_token from vault.decrypted_secrets where name = 'drain_token';
  if drain_url is null or drain_token is null then
    return null;
  end if;
  return net.http_post(
    url := drain_url,
    headers := jsonb_build_object('Authorization', 'Bearer ' || drain_token, 'Content-Type', 'application/json'),
    body := '{}'::jsonb,
    timeout_milliseconds := 25000
  );
end;
$$;
