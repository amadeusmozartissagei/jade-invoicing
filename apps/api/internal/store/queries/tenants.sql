-- name: GetCurrentTenant :one
select * from app.tenants where id = app.current_tenant_id();

-- name: LockTenant :exec
-- For a rule over all rows of a tenant, such as "at most 20 active keys":
-- requests that take this lock run one after another. It does not block the
-- foreign key checks of other inserts.
select 1 from app.tenants where id = app.current_tenant_id() for no key update;
