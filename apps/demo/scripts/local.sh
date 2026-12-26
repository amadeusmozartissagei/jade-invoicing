#!/usr/bin/env bash
# Runs the demo against the real API on this machine, for the end-to-end test
# and for working on the page:
#
#   TEST_DATABASE_URL=... bash scripts/local.sh dev      # or: start, after npm run build
#
# It makes two new tenants in the local database (scripts/local-db.sh) each
# time, so the day's limits start fresh. Their keys live in this process only.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${TEST_DATABASE_URL:?start the database first: bash scripts/local-db.sh start}"

API=127.0.0.1:3101
DEMO=127.0.0.1:3100
typst=../api/.bin/typst
[ -f "$typst" ] || typst=$typst.exe
export JADE_TYPST_BIN=${JADE_TYPST_BIN:-$(cd ../api && pwd -W 2>/dev/null || pwd)/.bin/${typst##*/}}

work=$(mktemp -d)
trap 'kill $(jobs -p) 2>/dev/null; rm -rf "$work"' EXIT
(cd ../api && go build -o "$work/" ./internal/demoserver ./cmd/admin)
"$work/demoserver" -addr "$API" -demo "$DEMO" &
curl -fsS --retry 60 --retry-delay 1 --retry-all-errors -o /dev/null "http://$API/readyz" 2>/dev/null

tenant() { DATABASE_URL=$TEST_DATABASE_URL "$work/admin" create-tenant "$@" 2>/dev/null; }
JADE_DEMO_DE_KEY=$(tenant -name "Muster Software GmbH" -jurisdiction DE -timezone Europe/Berlin)
JADE_DEMO_JP_KEY=$(tenant -name "見本茶舗株式会社" -jurisdiction JP -timezone Asia/Tokyo -jp-tax-rounding down)
export JADE_DEMO_DE_KEY JADE_DEMO_JP_KEY JADE_API_URL=http://$API
# The API accepts https only; demoserver sends to $DEMO whatever the name is.
DEMO_URL=https://demo.example SECRETS_FILE=$work/secrets node scripts/seed.ts
set -a
. "$work/secrets"
set +a

node node_modules/next/dist/bin/next "${1:-dev}" -p "${DEMO##*:}" -H "${DEMO%%:*}"
