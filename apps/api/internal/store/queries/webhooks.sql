-- Webhook endpoints and deliveries (data-model.md, "Events and webhooks";
-- ADR 0022). The fan-out that creates deliveries is in httpserver/issue.go.

-- name: InsertWebhookEndpoint :one
-- The ID comes from the API, because the secret is encrypted for it.
insert into app.webhook_endpoints (id, tenant_id, url, event_types, enabled, secret_ciphertext, secret_key_id)
values (@id, app.current_tenant_id(), @url, @event_types, @enabled, @secret_ciphertext, @secret_key_id)
returning *;

-- name: CountWebhookEndpoints :one
select count(*) from app.webhook_endpoints;

-- name: GetWebhookEndpoint :one
select * from app.webhook_endpoints where id = @id;

-- name: GetWebhookEndpointForUpdate :one
select * from app.webhook_endpoints where id = @id for update;

-- name: UpdateWebhookEndpoint :one
update app.webhook_endpoints set
  url             = @url,
  event_types     = @event_types,
  enabled         = @enabled,
  disabled_reason = @disabled_reason
where id = @id
returning *;

-- name: RotateWebhookSecret :one
-- The current secret signs for another 24 hours (ADR 0009, W4).
update app.webhook_endpoints set
  previous_secret_ciphertext = secret_ciphertext,
  previous_secret_key_id     = secret_key_id,
  previous_secret_expires_at = now() + interval '24 hours',
  secret_ciphertext          = @secret_ciphertext,
  secret_key_id              = @secret_key_id
where id = @id
returning *;

-- name: ListWebhookEndpoints :many
select * from app.webhook_endpoints
where sqlc.narg(after_created_at)::timestamptz is null
   or (created_at, id) < (sqlc.narg(after_created_at)::timestamptz, sqlc.narg(after_id)::uuid)
order by created_at desc, id desc
limit @row_limit;

-- name: ListWebhookDeliveries :many
select sqlc.embed(d), v.type as event_type
from app.webhook_deliveries d
join app.events v on v.id = d.event_id
where d.endpoint_id = @endpoint_id
  and (sqlc.narg(status)::text is null or d.status = sqlc.narg(status))
  and (sqlc.narg(after_created_at)::timestamptz is null
       or (d.created_at, d.id) < (sqlc.narg(after_created_at)::timestamptz, sqlc.narg(after_id)::uuid))
order by d.created_at desc, d.id desc
limit @row_limit;

-- name: GetWebhookDeliveryForUpdate :one
select sqlc.embed(d), v.type as event_type, e.enabled as endpoint_enabled
from app.webhook_deliveries d
join app.events v on v.id = d.event_id
join app.webhook_endpoints e on e.id = d.endpoint_id
where d.id = @id
for update of d;

-- name: RestartWebhookDelivery :one
-- The schedule starts over; the log of attempts stays.
update app.webhook_deliveries set status = 'pending', attempt_count = 0, next_attempt_at = now()
where id = @id
returning *;

-- ---------- what the delivery worker does (worker/deliver.go) ----------

-- name: GetDeliveryForAttempt :one
-- wait_seconds is 0 when the delivery is due. The row stays locked until the
-- attempt is claimed, so two messages for one delivery cannot both send it.
select d.status, d.attempt_count, d.event_id, d.endpoint_id,
       greatest(0, ceil(extract(epoch from coalesce(d.next_attempt_at, now()) - now())))::int as wait_seconds,
       v.payload::text as payload,
       e.enabled, e.url, e.secret_ciphertext, e.secret_key_id,
       e.previous_secret_ciphertext, e.previous_secret_key_id,
       coalesce(e.previous_secret_expires_at > now(), false)::boolean as previous_secret_valid
from app.webhook_deliveries d
join app.events v on v.id = d.event_id
join app.webhook_endpoints e on e.id = d.endpoint_id
where d.id = @id
for update of d;

-- name: ClaimDelivery :exec
update app.webhook_deliveries set next_attempt_at = now() + make_interval(secs => @lease_seconds) where id = @id;

-- name: FinishDeliveryAttempt :execrows
-- wait_seconds is null when there is no further attempt. No row means that
-- the attempt was recorded already, by another message for the delivery.
update app.webhook_deliveries set
  status               = @status,
  attempt_count        = attempt_count + 1,
  last_attempt_at      = @started_at,
  last_response_status = @response_status,
  last_error           = @error,
  next_attempt_at      = now() + make_interval(secs => sqlc.narg(wait_seconds)::float8),
  succeeded_at         = case when @status = 'succeeded' then now() end
where id = @id and status = 'pending' and attempt_count = @attempts_before;

-- name: InsertWebhookAttempt :exec
-- Numbers go on after a redelivery, which starts the schedule over.
insert into app.webhook_attempts (tenant_id, delivery_id, attempt_no, started_at, duration_ms, response_status, error)
select app.current_tenant_id(), @delivery_id::uuid, coalesce(max(attempt_no), 0) + 1,
       @started_at::timestamptz, @duration_ms::int, sqlc.narg(response_status)::smallint, sqlc.narg(error)::text
from app.webhook_attempts where delivery_id = @delivery_id::uuid;

-- name: EndDelivery :exec
-- A delivery that ends without another attempt.
update app.webhook_deliveries set status = 'dead', next_attempt_at = null, last_error = @reason::text
where id = @id and status = 'pending';

-- name: DisableWebhookEndpoint :execrows
-- Only the URL that answered: the client may have changed it meanwhile.
update app.webhook_endpoints set enabled = false, disabled_reason = @reason::text
where id = @id and url = @url and enabled;

-- name: InsertSystemAuditLog :exec
-- For what the platform does on its own.
insert into app.audit_log (tenant_id, actor_type, action, subject_type, subject_id)
values (app.current_tenant_id(), 'system', @action, @subject_type::text, @subject_id::uuid);
