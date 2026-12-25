-- The newest migration applied to this database, so /readyz can tell when the
-- deployed code needs one that was never pushed (ADR 0018). The Supabase CLI
-- keeps the list in a schema that jade_api cannot read.
create function app.schema_version() returns text
language sql stable security definer
set search_path = ''
as $$ select max(version) from supabase_migrations.schema_migrations $$;

revoke execute on function app.schema_version() from public;
grant execute on function app.schema_version() to jade_api;
