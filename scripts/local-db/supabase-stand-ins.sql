-- What the migrations and tests expect from a Supabase project, for a plain
-- Postgres without Docker (ADR 0018). Loaded by scripts/local-db.sh before
-- the migrations. pgmq is the real thing, from its own SQL file; the parts
-- below only record what they are asked to do. CI runs the same tests on the
-- real Supabase stack, so these stand-ins never decide whether a change ships.

create role anon nologin noinherit;
create role authenticated nologin noinherit;
create role service_role nologin noinherit bypassrls;

-- pg_cron: jobs are recorded and never run. Scheduling a name again replaces
-- the job, as pg_cron does.
create schema cron;
comment on schema cron is 'stand-in'; -- TestMigrationsApplied looks for it
create table cron.job (
  jobid    bigint generated always as identity primary key,
  jobname  text unique,
  schedule text not null,
  command  text not null,
  active   boolean not null default true
);
create function cron.schedule(job_name text, schedule text, command text) returns bigint
language sql as $$
  insert into cron.job (jobname, schedule, command) values ($1, $2, $3)
  on conflict (jobname) do update set schedule = excluded.schedule, command = excluded.command
  returning jobid
$$;

-- pg_net: requests are recorded and never sent.
create schema net;
create table net.http_request_queue (
  id                   bigint generated always as identity primary key,
  url                  text not null,
  headers              jsonb not null,
  body                 jsonb,
  timeout_milliseconds integer not null
);
create function net.http_post(
  url text,
  body jsonb default '{}',
  params jsonb default '{}',
  headers jsonb default '{"Content-Type": "application/json"}',
  timeout_milliseconds integer default 5000
) returns bigint
language sql as $$
  insert into net.http_request_queue (url, headers, body, timeout_milliseconds) values ($1, $4, $2, $5)
  returning id
$$;

-- Vault: NOT encrypted. Test values only.
create schema vault;
create table vault.secrets (
  id          uuid primary key default gen_random_uuid(),
  name        text unique,
  description text not null default '',
  secret      text not null
);
create view vault.decrypted_secrets as
  select id, name, description, secret as decrypted_secret from vault.secrets;
create function vault.create_secret(new_secret text, new_name text default null, new_description text default '')
returns uuid
language sql as $$
  insert into vault.secrets (secret, name, description) values ($1, $2, $3) returning id
$$;

-- Storage: only the table the migrations write to. The Storage tests need the
-- real service, so they skip here and run in CI.
create schema storage;
create table storage.buckets (
  id                 text primary key,
  name               text not null unique,
  public             boolean not null default false,
  file_size_limit    bigint,
  allowed_mime_types text[]
);

-- The Supabase CLI's list of applied migrations, filled by local-db.sh.
create schema supabase_migrations;
create table supabase_migrations.schema_migrations (
  version    text primary key,
  statements text[],
  name       text
);
