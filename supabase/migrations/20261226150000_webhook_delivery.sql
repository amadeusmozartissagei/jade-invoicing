-- The schedule asks for a drain when any queue has a message (ADR 0022, V9).
--
-- Until now the function named the queues it looked at, so each migration that
-- added a queue replaced it with a longer list (20261123120000,
-- 20261226140000). pgmq knows its queues, and the drain endpoint works on all
-- of them.
--
-- Additive: the version of the API that runs when this is pushed reads
-- render_pdf and write_xrechnung. Webhook messages cannot exist yet, because it has no
-- operation that creates an endpoint.
create or replace function app.request_queue_drain() returns bigint
language plpgsql
set search_path = ''
as $$
declare
  queue       text;
  waiting     boolean := false;
  drain_url   text;
  drain_token text;
begin
  for queue in select queue_name from pgmq.meta loop
    execute format('select exists (select 1 from pgmq.%I where vt <= now())', 'q_' || queue) into waiting;
    exit when waiting;
  end loop;
  if not waiting then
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
