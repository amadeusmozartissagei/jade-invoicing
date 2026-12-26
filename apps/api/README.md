# apps/api

The jade-invoicing HTTP API: one Go server (ADR 0004), deployed to Vercel as the project `jade-invoicing-api`. The contract is [`openapi/openapi.yaml`](../../openapi/openapi.yaml); tooling choices are in ADR 0010.

## Requirements

- Go 1.27.5 or newer (the `go` line in `go.mod`)
- The PostgreSQL 17 binaries (`initdb`, `pg_ctl`, `psql`), for the database tests. Windows: `scoop install postgresql17`
- [Supabase CLI](https://supabase.com/docs/guides/local-development/cli/getting-started), to push migrations
- Typst v0.15.1, for the PDF tests: `sh scripts/fetch-typst.sh` puts it in `.bin/` (ignored) after checking its SHA-256
- `pdftotext` and `pdfdetach` (Poppler), for the PDF tests, which read the text and the attached XML back
- `golangci-lint` v2.15.0, for linting
- `sqlc` v1.31.1, for `go generate` (`go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1`; it builds without cgo, but the first build takes several minutes)

## Commands

Run from `apps/api` unless noted.

```bash
go run ./cmd/api                      # serves on :8080 (PORT overrides)
go test ./...                         # tests skip without TEST_DATABASE_URL, typst, or pdftotext (and fail in CI)
go generate ./...                     # regenerate internal/api (oapi-codegen) and internal/store (sqlc)
golangci-lint run ./...
```

## Health checks

- `GET /healthz`: the process is up, and the deployed commit. Never touches the database.
- `GET /readyz`: asks for the schema version as `jade_api`; `200` when the database answers within 5 seconds and has every migration this build needs, `503` otherwise. The log names the missing migration. `.github/workflows/keep-alive.yml` calls it twice a day so the Supabase Free project does not pause (ADR 0013).

## Internal endpoints

- `POST /internal/queue/drain`: works through the job queues (`write_xrechnung`, `render_pdf`, `webhook_deliveries`) at the same time and answers counts per queue. Each file queue makes one file at a time; webhooks go out 16 at once. It answers within 23 seconds: it starts no file after 15 and no webhook after 6 (ADR 0022, V5). A `pg_cron` job calls it through `pg_net` every 10 seconds when a message is waiting and Vault holds `drain_url` and `drain_token` (ADR 0017, D5). Needs `Authorization: Bearer <JADE_DRAIN_TOKEN>`; anything else gets `401`. Not part of the public contract.
- `GET /internal/status`: six numbers with their limits, such as the size of the database and the age of the oldest waiting job. `200` when all is well, `503` when somebody has to look, for example because a file failed. `.github/workflows/status.yml` asks twice a day (ADR 0027). Needs `Authorization: Bearer <JADE_STATUS_TOKEN>`. What to do about each number: [runbook](../../docs/operations/runbook.md).

## Environment

| Variable | Used by | What |
|---|---|---|
| `JADE_API_DATABASE_URL` | `cmd/api` | Connection as `jade_api` through the transaction pooler. Unset: the server starts, `/healthz` works, `/readyz` answers `503`, `/v1` answers `500` |
| `DATABASE_URL` | `cmd/admin` | Connection as `postgres`. Never passed as a flag, so it stays out of shell history |
| `PORT` | `cmd/api` | Listen port, default 8080; Vercel sets it |
| `JADE_DRAIN_TOKEN` | `cmd/api` | Bearer token of `/internal/queue/drain`, the same value as the Vault secret `drain_token`. Unset: the endpoint answers `401` to everyone |
| `JADE_STATUS_TOKEN` | `cmd/api` | Bearer token of `/internal/status`, the same value as the GitHub secret of that name. Unset: the endpoint answers `401` to everyone |
| `JADE_S3_ENDPOINT`, `JADE_S3_REGION`, `JADE_S3_ACCESS_KEY_ID`, `JADE_S3_SECRET_ACCESS_KEY` | `cmd/api` | Supabase Storage's S3 endpoint and access key (ADR 0017, P5). Unset: renders fail and stay queued; `GET /files` answers `500` once a file exists |
| `JADE_WEBHOOK_KEYS` | `cmd/api` | Keys that encrypt webhook secrets, `<id>:<base64 of 32 bytes>`, comma-separated; the first one encrypts, all decrypt (see [Webhook secrets](#webhook-secrets)). Unset or not valid: creating an endpoint and rotating a secret answer `503`, and deliveries wait |
| `JADE_TYPST_BIN` | `cmd/api` | Typst binary for local runs. The Vercel build embeds the binary instead (`-tags typst_embedded`, see `vercel.json`) |
| `TEST_DATABASE_URL` | tests, `internal/loadtest`, `internal/demoserver` | The local database as `postgres`. A database on another machine is refused |
| `TEST_S3_ENDPOINT`, `TEST_S3_REGION`, `TEST_S3_ACCESS_KEY_ID`, `TEST_S3_SECRET_ACCESS_KEY` | tests in CI | The real Storage. Unset: an in-memory store. Values: `STORAGE_S3_URL`, `S3_PROTOCOL_REGION`, `S3_PROTOCOL_ACCESS_KEY_ID`, `S3_PROTOCOL_ACCESS_KEY_SECRET` from `supabase status -o env` |
| `PDF_SAMPLE_DIR` | tests | When set, `internal/invoicepdf` writes sample PDFs there, for the validators below |

## Creating a tenant

```bash
DATABASE_URL=postgresql://postgres:postgres@127.0.0.1:44322/postgres go run ./cmd/admin create-tenant -name "Beispiel GmbH" -jurisdiction DE -timezone Europe/Berlin
```

JP tenants also need `-jp-tax-rounding down|up|half_up`. The command creates the tenant, an empty seller profile, and the first API key in one transaction. It prints the key once on stdout (IDs go to stderr), and only the key's SHA-256 is stored. Use synthetic names only. `go run ./cmd/admin create-tenant -h` lists the other flags.

A key can only be created with another key, so a tenant that lost its last one needs the operator:

```bash
DATABASE_URL=... go run ./cmd/admin create-key -tenant <tenant ID> -name replacement
```

The lost keys keep working until the tenant revokes them with the new one (ADR 0026).

## Webhook secrets

`JADE_WEBHOOK_KEYS` is made once per environment and kept with the other secrets:

```bash
echo "k1:$(openssl rand -base64 32)"
```

Losing the key makes every stored signing secret unreadable; each client then has to rotate. To change the key, put a new one with a new ID in front (`k2:...,k1:...`) and deploy. New secrets use it, and old ones still open. Then encrypt the old ones again, and remove the old key from the list:

```bash
DATABASE_URL=... JADE_WEBHOOK_KEYS=k2:...,k1:... go run ./cmd/admin reencrypt-webhook-secrets
```

It is one transaction and prints only the number of endpoints. When a secret does not open, it names the endpoint and changes nothing.

## Making failed files again

A file that could not be made after 5 attempts has the status `failed` in `GET /v1/invoices/{id}/files`; the cause is in the log line `queue message given up`. After fixing the cause:

```bash
DATABASE_URL=... go run ./cmd/admin requeue-files -invoice <document ID>   # or -all, for every tenant
```

It prints each file it queues. Repeating it is safe: only failed files are queued, and a document never gets a second file of a kind (ADR 0019).

## Tests

```bash
bash ../../scripts/local-db.sh start   # first use: creates the database and applies the migrations
export TEST_DATABASE_URL=postgresql://postgres:postgres@127.0.0.1:44322/postgres
go test ./...
bash ../../scripts/local-db.sh reset   # after adding or changing a migration
```

No Docker (ADR 0018). `pgmq` is the real one; `pg_cron`, `pg_net`, Vault, and the Storage table are stand-ins, and files go to an in-memory store. CI runs the same tests on the real Supabase stack. Tests that need the real thing skip locally and fail in CI if it is missing.

### PDF validators

```bash
sh scripts/fetch-validators.sh        # veraPDF, Mustang, KoSIT into .bin/, about 100 MB; on Windows also a Java
mkdir -p .bin/samples .bin/xml-samples
PDF_SAMPLE_DIR="$PWD/.bin/samples" XML_SAMPLE_DIR="$PWD/.bin/xml-samples" \
  go test ./internal/invoicepdf ./internal/cii ./internal/worker -run TestWrite -count=1
sh scripts/validate-xml.sh .bin/xml-samples
sh scripts/validate-pdfs.sh .bin/samples
```

CI runs the same scripts (ADR 0020, ADR 0021). They need Java 11 or newer, except on Windows.

## Layout

| Path | What |
|---|---|
| `cmd/api` | Entrypoint; Vercel's Go preset starts it and sets `PORT` |
| `internal/api` | Generated from the contract by `oapi-codegen`, plus a generated copy of `openapi.yaml` that the server embeds; do not edit either |
| `cmd/admin` | Operator command (`create-tenant`, `create-key`, `requeue-files`, `reencrypt-webhook-secrets`), runs as `postgres`; not deployed |
| `internal/httpserver` | Routes, middleware (API key auth and the per-request tenant transaction, request validation), and handlers |
| `internal/apikey` | API key format: generate, parse, hash (ADR 0012) |
| `internal/reqvalidate` | Checks requests against the embedded contract and maps failures to field errors |
| `internal/admin` | What `cmd/admin` does: create tenants and keys, queue failed files again, encrypt webhook secrets with a new key |
| `internal/problem` | RFC 9457 error responses (codes in `docs/api/errors.md`) |
| `internal/db` | Postgres pool (`pgx`, exec mode) and the transactions that set the tenant for RLS: `InTenantTx`, and `InTenantSnapshot` for reads |
| `internal/store` | Queries: SQL in `queries/`, Go generated by `sqlc` from it and `supabase/migrations` (`sqlc.yaml`); `FindAPIKey` is hand-written. The schema's acceptance tests are in `schema_test.go` |
| `internal/dbtest` | Test helpers: a pool as `postgres` for setup, and one that runs as `jade_api` |
| `internal/loadtest` | Load test against the local database (`docs/operations/load-test.md`); not deployed |
| `internal/contracttest` | Test helper that checks responses against the contract |
| `internal/invoicepdf` | Renders an issued document as PDF/A-3b with Typst; the template and fonts are in `assets/` (Noto Sans and Noto Sans JP, SIL OFL 1.1, licenses beside them) |
| `internal/cii` | Writes a German document as CII XML, for XRechnung and ZUGFeRD, and checks whether it can be valid (ADR 0020). `codes/` has the countries and units the validator knows |
| `internal/zugferd` | Finishes a Typst PDF with an attached CII file as a ZUGFeRD file (ADR 0021) |
| `internal/objstore` | Supabase Storage through its S3 protocol: upload, presigned downloads, and deleting the files of one document (`aws-sdk-go-v2`) |
| `internal/objstoretest`, `internal/typsttest` | Test helpers: the file store, and the Typst binary |
| `internal/worker` | Drains the `pgmq` queues, with the handlers that make the PDF (`render_pdf`) and the XRechnung (`write_xrechnung`) and deliver webhooks (`webhook_deliveries`), and keeps the state of each file job |
| `internal/webhook` | Sending without the database: signing secrets and their encryption, the signature, the retry schedule, and the HTTP client that refuses internal addresses |
| `scripts/fetch-validators.sh`, `scripts/validate-xml.sh`, `scripts/validate-pdfs.sh` | Download the pinned PDF and e-invoice validators, and run them on the samples |
| `scripts/fetch-typst.sh` | Downloads the pinned Typst release (Apache-2.0) and checks its SHA-256; the binary is never committed |

## Database role

The API connects as `jade_api`, which owns nothing and is under row-level security (ADR 0007, ADR 0011). The migrations create it without a password, so no secret is in the repository. On a Supabase project, after `supabase db push`, set the password once as `postgres` with `psql`'s `\password jade_api` (it prompts, and sends only a hash), or send a SCRAM verifier you computed yourself, store it with the deployment's other secrets (locally `JADE_API_DATABASE_URL` in the ignored `.env.local`), and connect through the transaction pooler (port 6543) with the user name `jade_api.<project_ref>`.

Tests never log in as `jade_api`: they connect as `postgres` and run `SET ROLE jade_api`, which needs a direct connection such as the local database's.
