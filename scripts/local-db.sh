#!/usr/bin/env bash
# A Postgres for the API tests without Docker (ADR 0018). Needs the PostgreSQL
# 17 binaries (Windows: scoop install postgresql17) and curl.
#
#   bash scripts/local-db.sh start   create it on first use, then start it
#   bash scripts/local-db.sh reset   drop the database and apply all migrations
#   bash scripts/local-db.sh stop
#
# It listens on 127.0.0.1:44322, the port of the Supabase local stack. A second
# worktree needs its own: LOCAL_DB_PORT=44323 bash scripts/local-db.sh start
set -euo pipefail
cd "$(dirname "$0")/.."

PORT=${LOCAL_DB_PORT:-44322}
DIR=apps/api/.bin/pg # ignored by Git
DATA=$DIR/data
export PGHOST=127.0.0.1 PGPORT=$PORT PGPASSWORD=postgres PGCONNECT_TIMEOUT=5
export PGOPTIONS='-c client_min_messages=warning'

# pgmq as plain SQL: the version Supabase runs, checked against its digest.
PGMQ_VERSION=1.5.1
PGMQ_SHA256=65b9302faa660539584769a572b57f2df76ccf1b3a2153c37cefc57b8db633e9
PGMQ_SQL=$DIR/pgmq-$PGMQ_VERSION.sql

die() { echo "local-db: $*" >&2; exit 1; }
run() { psql -X -q -v ON_ERROR_STOP=1 "$@" >/dev/null; }

fetch_pgmq() {
  [ -f "$PGMQ_SQL" ] && return
  curl -fsSL -o "$PGMQ_SQL.tmp" \
    "https://raw.githubusercontent.com/pgmq/pgmq/v$PGMQ_VERSION/pgmq-extension/sql/pgmq.sql"
  echo "$PGMQ_SHA256  $PGMQ_SQL.tmp" | sha256sum -c - >/dev/null || die "pgmq.sql does not match its digest"
  mv "$PGMQ_SQL.tmp" "$PGMQ_SQL"
}

running() { pg_ctl -D "$DATA" status >/dev/null 2>&1; }

# As on Supabase, postgres is not a superuser: it may create roles and
# databases and bypasses RLS. The superuser is supabase_admin.
create_cluster() {
  local pw=$DIR/pw
  echo postgres >"$pw"
  initdb -D "$DATA" -U supabase_admin --pwfile="$pw" -A scram-sha-256 -E UTF8 --locale=C >/dev/null
  rm -f "$pw"
}

start() {
  mkdir -p "$DIR"
  fetch_pgmq
  running && return
  [ -d "$DATA" ] || create_cluster
  pg_ctl -D "$DATA" -w -l "$DIR/postgres.log" \
    -o "-p $PORT -c listen_addresses=127.0.0.1 -c max_connections=200 -c fsync=off" start >/dev/null ||
    die "Postgres did not start; see $DIR/postgres.log (is port $PORT in use?)"
}

migrate() {
  psql -X -q -v ON_ERROR_STOP=1 -U supabase_admin -d template1 >/dev/null <<'SQL'
drop database if exists postgres with (force);
do $$
declare r text;
begin
  foreach r in array array['jade_api', 'anon', 'authenticated', 'service_role'] loop
    execute format('drop role if exists %I', r);
  end loop;
  if not exists (select 1 from pg_roles where rolname = 'postgres') then
    create role postgres login createrole createdb bypassrls password 'postgres';
    grant pg_monitor to postgres with admin option;
  end if;
end
$$;
create database postgres owner postgres;
SQL
  run -U supabase_admin -d postgres -c 'grant create on database postgres to postgres'
  # service_role bypasses RLS, which only a role that does so may grant.
  run -U postgres -d postgres -f scripts/local-db/supabase-stand-ins.sql -f "$PGMQ_SQL"
  local f v
  for f in supabase/migrations/*.sql; do
    v=${f##*/}
    v=${v%%_*}
    # The extensions are what the stand-ins and pgmq.sql replace.
    case $f in *_enable_extensions.sql) continue ;; esac
    run -U postgres -d postgres -1 -f "$f" \
      -c "insert into supabase_migrations.schema_migrations (version) values ('$v')" || die "migration failed: $f"
  done
}

case ${1:-} in
start)
  fresh=0
  [ -d "$DATA" ] || fresh=1
  start
  if [ "$fresh" = 1 ]; then migrate; fi
  echo "export TEST_DATABASE_URL=postgresql://postgres:postgres@127.0.0.1:$PORT/postgres"
  ;;
reset)
  start
  migrate
  ;;
stop) running && pg_ctl -D "$DATA" -m fast stop >/dev/null || true ;;
*) die "usage: local-db.sh start|reset|stop" ;;
esac
