-- Webhook endpoints and deliveries (data-model.md, "Events and webhooks";
-- ADR 0022). The fan-out that creates deliveries is in httpserver/issue.go.

-- name: InsertWebhookEndpoint :one
-- The ID comes from the API, because the secret is encrypted for it.
insert into app.webhook_endpoints (id, tenant_id, url, event_types, enabled, secret_ciphertext, secret_key_id)
values (@id, app.current_tenant_id(), @url, @event_types, @enabled, @secret_ciphertext, @secret_key_id)
returning *;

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
