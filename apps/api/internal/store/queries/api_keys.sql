-- FindAPIKey is hand-written in api_keys.go: sqlc cannot see the columns of a
-- function that returns a table.

-- name: KeyUseIsDue :one
-- Whether TouchAPIKey has something to write. A request asks this inside its
-- transaction and writes after it (ADR 0019, ADR 0025).
select exists (
  select 1 from app.api_keys
  where id = @id
    and (last_used_at is null or last_used_at < now() - interval '1 minute')
)::boolean as due;

-- name: TouchAPIKey :exec
-- At most one write per key per minute, so authentication does not write on
-- every request. SKIP LOCKED: if another request of the same key holds the
-- row, or one that revokes the key, this one skips the touch instead of
-- waiting for that request to end (ADR 0014).
update app.api_keys
set last_used_at = now()
where id = (
  select k.id from app.api_keys k
  where k.id = @id
    and (k.last_used_at is null or k.last_used_at < now() - interval '1 minute')
  for update skip locked
);

-- name: GetAPIKey :one
select * from app.api_keys where id = @id;

-- name: InsertAPIKey :one
insert into app.api_keys (tenant_id, name, prefix, secret_hash, expires_at)
values (app.current_tenant_id(), @name, @prefix, @secret_hash, @expires_at)
returning *;

-- name: RevokeAPIKey :one
update app.api_keys set revoked_at = now() where id = @id and revoked_at is null
returning *;

-- name: CountActiveAPIKeys :one
select count(*) from app.api_keys where revoked_at is null and (expires_at is null or expires_at > now());

-- name: ListAPIKeys :many
select * from app.api_keys
where sqlc.narg(after_created_at)::timestamptz is null
   or (created_at, id) < (sqlc.narg(after_created_at)::timestamptz, sqlc.narg(after_id)::uuid)
order by created_at desc, id desc
limit @row_limit;
