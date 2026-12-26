# jade-invoicing: project context

`jade-invoicing` (JApan + DEutschland) is an invoicing platform for Japanese and German invoice rules.

This file carries over the decisions made before this repository existed. Read it at the start of every session. Update it when a decision changes. Detailed reasoning goes in `docs/adr/`, not here.

> This repository is public. Keep personal data (phone, ID numbers, address) and any confidential employer details out of it.

## Owner

Hamza Pratama, software engineer, Informatics graduate from Universitas Negeri Semarang (2026). Background:

- Backend work on a multi-tenant e-KYC platform at Lintasarta: partner REST APIs, asynchronous verification, callbacks, Postgres, Redis, object storage.
- Full-stack internal apps (Next.js, TypeScript, Supabase).
- Applied computer vision: liveness detection with YOLO/PyTorch and TrOCR fine-tuning.

Portfolio: https://hamza-pratama.is-a.dev

Chat with him in casual Indonesian (lo/gw). Code, commits, and docs are in English.

## Why this project exists

He is targeting software engineering jobs in **Japan and Germany**. On 2026-10-28 we sampled job boards: Japan Dev (~278 listings), TokyoDev (135), and Arbeitnow (287 German tech listings). Findings:

- Entry-level roles are scarce. Most ask for 3–5 years of experience, so the portfolio has to show production-grade engineering, not tutorials.
- Skills common to both countries: Python, AWS, Docker/Kubernetes, Postgres, CI/CD, TypeScript/React. Go is notable in Japanese fintech (Money Forward, PayPay group).
- Fintech is the largest employer on English-speaking Japan boards.
- German employers value data-protection awareness (GDPR/DSGVO).

The goal: one deep, deployed, well-documented project that he can defend in interviews. Breadth matters less than depth.

The project started as an e-KYC platform and was changed to invoicing on 2026-11-01, because the AI part of e-KYC could not run well on free hosting. See `docs/adr/0001-pivot-to-invoicing-on-free-tier.md`.

## The project

An open-source, multi-tenant **invoicing platform that follows Japanese and German invoice rules**. A client company integrates it through an API to issue compliant invoices to its customers.

1. A tenant (client company) registers and gets API keys.
2. The client manages its customers and creates invoices (draft, then issued; issued invoices are immutable and corrected only by credit notes).
3. The platform applies country rules: tax rates, rounding, required fields, and invoice numbering.
4. Output: a PDF, and for Germany a structured e-invoice (XRechnung XML, ZUGFeRD hybrid PDF).
5. Events (issued, paid, voided) go to the client by webhook (HMAC-signed, with retries and idempotency) and through status polling.
6. A public demo page shows the whole flow with the live API (the admin dashboard was dropped, see the roadmap).
7. GDPR features: field-level encryption of personal data, retention policies, and data subject export and erasure. Erasure conflicts with legally required invoice retention, and resolving that is a planned design topic.

### Domain scope

Researched on 2026-11-01. Details and primary sources are in `docs/domain/`.

- **Japan:** the Qualified Invoice System (適格請求書等保存方式), in force since October 2023. Registration number `T` + 13 digits, rates 10% and 8% (food 1% from April 2027 to March 2029), tax rounded once per rate per invoice, return and corrected invoices, 7-year retention.
- **Germany:** B2B e-invoicing. Everyone must be able to receive E-Rechnungen since 2025. Issuers may still send PDF or paper until end of 2026, or end of 2027 if their prior-year turnover was at most €800,000. Formats: XRechnung (EN 16931) and ZUGFeRD 2.0.1+ except MINIMUM and BASIC-WL. The XML is the invoice. Rates 19% and 7%, sequential invoice numbers, 8-year retention.
- Do not write a regulatory claim into code or docs without a source. Known gaps are listed in `docs/domain/README.md`.

### Hard constraints

- **Fully free to run.** Every deployed component must run at $0 on free tiers. If a choice needs a paid plan or a beta feature, it needs an ADR. Free-tier limits and their sources are recorded in ADR 0001.
- Build everything from scratch. No code, vendor names, client names, endpoints, or internal details from Lintasarta.
- Synthetic data only. No real companies, real registration or tax numbers, or real people in the repository, tests, or demos.
- Open-source dependencies only. Record the license of anything non-trivial.

## Stack decisions (agreed)

| Part | Choice | Reason |
|---|---|---|
| Public REST API, webhook dispatcher | **Go** on Vercel (Go runtime, beta) | Common in Japanese fintech; free on Vercel Hobby |
| Demo page | **Next.js + TypeScript** on Vercel | His existing strength |
| Database, auth, file storage | **Supabase** (Postgres, Auth, Storage) | Free tier; real Postgres |
| Background jobs and retries | Supabase `pgmq` + `pg_cron` + `pg_net` | Vercel Hobby cron runs only once a day |
| Infrastructure as code | Terraform (Vercel and Supabase providers) | IaC signal without AWS cost |
| CI/CD | GitHub Actions | Free for public repositories |
| Local environment | Native Postgres 17, `scripts/local-db.sh` | No Docker on his machine (ADR 0018) |

Free-tier limits that shape the design (details and sources in ADR 0001):

- Vercel function request and response bodies are capped at 4.5 MB. Large files go directly to Supabase Storage through signed URLs.
- Vercel Hobby is for non-commercial use only. That is fine for an open-source portfolio.
- A Supabase Free project pauses after a week without activity. The live demo needs a keep-alive job.

Settled:

- The repository name is `jade-invoicing` (ADR 0002).
- Layout: `apps/api` (one Go module, one HTTP server via the Vercel Go preset, `cmd/api/main.go`) and `apps/demo` (Next.js) as two Vercel projects; `openapi/`, `supabase/`, `infra/terraform/` at the root (ADR 0004, ADR 0023).
- Go: standard library `net/http` routing; `pgx` v5 in `QueryExecModeExec` (tested through the transaction pooler; simple protocol is the fallback) with `sqlc`; tenant set per transaction with `set_config(..., true)` for RLS (ADR 0005). ADR template: `docs/adr/template.md`.
- Background jobs: `pgmq` queues, drained by a Go endpoint on Vercel that `pg_cron` + `pg_net` call every few seconds (ADR 0003).
- Data model: `docs/design/data-model.md` (ADR 0007). API contract: `openapi/openapi.yaml` (OpenAPI 3.1, hand-written) with Go generated by `oapi-codegen` ≥ v2.8.2 in strict `std-http-server` mode; RFC 9457 errors, `Idempotency-Key` on every `POST`, `If-Match` on drafts, keyset pagination, decimal strings for money (ADR 0008). Webhooks: Standard Webhooks signing, payloads without personal data, 10 attempts over ~3 days (ADR 0009). Design: `docs/design/api.md`; error codes: `docs/api/errors.md`. Supabase project: Free plan, Frankfurt, Data API off, RLS on by default. Database changes go through `supabase/migrations/`, not the dashboard.
- Skeleton and CI (ADR 0010): Go at the latest patch release (`apps/api/go.mod`); `libopenapi-validator` checks responses against the contract in tests and will drive request validation; `golangci-lint` v2; CI runs OpenAPI lint, Go lint/build/codegen-drift, and tests with `-race` against `supabase db start`; actions pinned to SHAs. Vercel project `jade-invoicing-api` (Root Directory `apps/api`, fra1, deploys from `main`). Dev commands: `apps/api/README.md`.
- Schema (ADR 0011): migrations `supabase/migrations/20261102120*` implement `docs/design/data-model.md`, with one test per acceptance criterion in `apps/api/internal/store/schema_test.go`. API role `jade_api` is created without a password (set by hand per environment). Money is plain `numeric` checked by `app.fits_currency` (rejects extra decimals instead of rounding); Go uses `shopspring/decimal` v1.6.0. `sqlc` v1.31.1 generates `apps/api/internal/store`. Every migration that adds functions in `app` must revoke `EXECUTE` from `PUBLIC`.
- Auth and validation (ADR 0012): keys `jade_sk_<prefix>_<secret>` in lowercase base32, SHA-256 of the secret stored, created by `apps/api/cmd/admin create-tenant` (as `postgres`, prints the key once). Every `/v1` request runs as: authenticate (identical `401`s, `403` if suspended) → one `db.InTenantTx` → validate against the embedded copy of `openapi.yaml` → handler. Responses are buffered: commit, then send; `4xx`/`5xx` roll back. Only implemented operations are routed. Server env var `JADE_API_DATABASE_URL`; without it `/healthz` works and `/v1` answers `500`.
- Customers and idempotency (ADR 0014): every `POST` runs `authenticate → idempotent → validate → handler`; keys stored only on `2xx` with an allowlist of headers (`Content-Type`, `Location`, `ETag`), 24 h, advisory-lock `409` for concurrent repeats, daily `pg_cron` cleanup. Customer changes are audited with field names only; no values in logs or audit. `TouchAPIKey` uses `skip locked` so requests of one key never queue.
- Invoice drafts and tax engine (ADR 0015, Proposed until he reviews it): pure `internal/invoicecalc` (exact decimals, tax once per rate, oracle-tested); drafts store totals with the tenant's current rounding; rates checked against supply date → period end → period start → today; `If-Match` per RFC 9110 (list, `*`, strong), `428` before validation via `routeIfMatch`; child rows written with `jsonb_to_recordset`, IDs passed as `text[]` in exec mode; buyer reference falls back to `-` for DE only.
- Issue, void, correct, outbox (ADR 0016, Proposed until he reviews it): one transaction locks invoice rows in id order, checks completeness (§ 14 Abs. 4 UStG / NTA required items; for Germany also ADR 0020), recomputes totals, copies parties, then takes the number; void issues a mirror credit note with the original's rounding and parties; events hold the Standard Webhooks envelope without personal data; fan-out is hand-written SQL (`pgmq.send` via `cross join lateral`) inserting deliveries for subscribed enabled endpoints and queue messages with IDs only; body checks are skipped only for operations without a request body.
- PDFs (ADR 0006, ADR 0017; D1–D6, D9–D11 Proposed until he reviews them): Typst v0.15.1, PDF/A-3b, rendered asynchronously. Issuing sends `render_pdf` (IDs only) in the issue transaction. `POST /internal/queue/drain` (bearer `JADE_DRAIN_TOKEN`, Vault `drain_url`/`drain_token` for `pg_cron`) renders, uploads to the private bucket `invoice-files` under `<tenant>/<invoice>/pdf/<sha256>.pdf` with an S3 access key, then inserts `invoice_files`. Every step is safe to repeat: deterministic bytes (`--creation-timestamp` = issue time), content-hash keys, `on conflict do nothing`. At most 5 attempts by `read_ct`. `GET /files` returns 5-minute SigV4 URLs. Typst is embedded only with `-tags typst_embedded` (Vercel `buildCommand`); locally and in CI, `scripts/fetch-typst.sh` puts it in `apps/api/.bin`. Render tests need `pdftotext`.
- Tests without Docker (ADR 0018): `scripts/local-db.sh start|reset|stop` gives a native Postgres with the real `pgmq` and stand-ins for `pg_cron`, `pg_net`, Vault, and the Storage table; files go to an in-memory store. CI runs the same tests on the real Supabase stack and decides. A migration that uses something new from Supabase needs a stand-in in `scripts/local-db/supabase-stand-ins.sql`. Push migrations (`supabase db push`) before merging the code that needs them.
- Correctness and recovery (ADR 0019): `GET` requests run in one read-only snapshot (`db.InTenantSnapshot`) and record the key's use afterwards; the drain reads one message at a time. A Japanese credit note's `supply_date` is the date of the return, its rates are the credited invoice's; Germany is unchanged. `app.invoice_file_jobs` holds each file from issue until it exists (`pending`, `failed`); `GET /files` shows it in `statuses`, and `cmd/admin requeue-files` queues failed ones again. A new kind of file adds its queue to `worker.queueOf`, a `requestFile` call at issue, and a `worker.Queue` with `FileGivenUp`. German documents without a buyer reference get `-` at issue.
- XRechnung (ADR 0020): `internal/cii` writes CII from stored amounts and never calculates; `worker.Document.CII()` is the only mapping from rows, used by the check at issue and by the drain. A German document between two businesses established in Germany is refused with `409 invoice_incomplete` when it cannot become an XRechnung; others get one when their data allows. Each case of `cii.Check` is also a KoSIT sample (`scripts/validate-xml.sh`), so a new rule needs a file that the validator rejects. German PDFs carry the EN 16931 XML and stay kind `pdf`. When a validator version changes, change `internal/worker/xrechnung.go` too.
- ZUGFeRD file (ADR 0021): `invoicepdf.Input.InvoiceXML` (CII, plain EN 16931 profile only) makes a render a ZUGFeRD file: Typst attaches `factur-x.xml`, `internal/zugferd` appends the XMP block as an incremental update and refuses any PDF not laid out as Typst 0.15.1 does. `scripts/fetch-validators.sh` and `scripts/validate-pdfs.sh` run veraPDF, Mustang, and KoSIT locally and in CI, on files that must pass and files that must fail; Mustang's exit code is not reliable.
- Webhooks (ADR 0022): `internal/webhook` signs, encrypts secrets (AES-256-GCM, `JADE_WEBHOOK_KEYS` = `<id>:<base64>,…`, first key encrypts), and dials public addresses only, checked in the dialer after DNS; `internal/worker/deliver.go` claims a delivery (30 s lease in `next_attempt_at`), sends without a transaction, and records. The drain runs all queues at the same time and takes the next message from the tenant served least; a queue sets `Workers` and `MessageTimeout`, and a handler returns `worker.Later` to name its next try. `app.request_queue_drain()` looks at every `pgmq` queue, so a new queue needs no change there. Never log or store the URL, the response, or Go's own network errors. A response with a one-time secret needs a `secret_redacted` member; the idempotency middleware then stores it without the secret.
- Tax categories (ADR 0024): `S` has a rate above 0, `AE` and `E` have 0, everywhere (database checks, `invoicecalc`, `app.tax_rates`). `categoryRule` in `httpserver/invoices.go` decides which category a line may have: only `S` in Japan; a German credit note only those of the credited invoice; otherwise the seller's `small_business_from`/`_until` on the supply date decides between only `E` and never `E`. `AE` needs two businesses established in Germany (checked at issue). A new category needs a reason in `cii.exemptions`, words in `invoicepdf` `untaxed`, and KoSIT samples that pass and fail. Japan's 1% food rate is a row in `app.tax_rates`; a Japanese supply period accepts a rate valid on any of its days.
- Payments, number series, API keys (ADR 0025): `payment_status: paid` always means one `invoice.paid` event: from the payment that reaches `amount_due`, or from the issue when nothing is left to pay. Payments are never changed; credit notes do not count as payments. `formatsCollide` refuses a series that could repeat another one's number. A rule over all rows of a tenant takes `LockTenant` first; creating and revoking keys also read their own key again under it. A key's use is recorded after the request, never inside its transaction. A new operation needs a handler (compiler) and a route (`TestEveryOperationIsRouted`); a one-time secret goes in the member `secret` or `key`.
- Demo (ADR 0023): `apps/demo` calls the public API as two tenants from its own server; the browser never gets a key or a signed URL. No visitor text reaches the API: a new scenario goes in `lib/scenarios.ts`, with a buyer of its own, because the buyer is how `findInvoice` knows a run. The daily limit is a fixed set of idempotency keys (`lib/limits.ts`), never a counter. All state is read from the API; `lib/store.ts` holds only what may be lost. After a text changes, run `npm run fonts` (a test names missing characters). `internal/demoserver` is the API for its end-to-end test; the production code has no switch for private addresses. A tenant has at most 5 webhook endpoints. The words on a document are in its language, notes included.
- Erasure and export (ADR 0026): `POST /customers/{id}/erase` empties the row (a check constraint refuses leftovers) and deletes drafts and stored answers; issued documents stay, and `restricted_at` is derived from the customer's `erased_at`, never stored on them. An erased customer is `404` everywhere except in the export. `retention_until` is the last day to keep a document; only `POST /invoices/{id}/erase` with `no_duty_to_keep: true` deletes one after it, and a trigger refuses it earlier for every role. A new column or table with personal data needs a decision in the inventory of ADR 0026, a line in `EraseCustomer`, and the constraint. Never put personal data in `events`, `audit_log`, queues, or logs, because an erasure does not look there. A NUL character is refused in `reqvalidate` for all operations.
- Operations (ADR 0027): `.github/workflows/status.yml` asks `GET /internal/status` (own token `JADE_STATUS_TOKEN`) twice a day and fails when a number of `app.operations_status()` is over its limit in `httpserver/status.go`; a new number needs both. Vercel's allowances need the optional GitHub secret `VERCEL_USAGE_TOKEN`. Each Vercel project has one firewall rule per address (demo 200, API 1,200 in 10 minutes); a demo request causes up to 9 API calls, which count too. No backups; `docs/operations/runbook.md` has deploy, rollback, each secret, and a restore that was tried. A new secret needs a row there, a new control or threat a row in `docs/security/threat-model.md` with a test that really proves it (`TestThreatModelNamesRealTests` checks only that the name exists). `db.LocalConfig` is for everything that writes test data.
- Keep-alive (ADR 0013): `GET /readyz` asks for the schema version as `jade_api` (`200`; `503` when the database is down or lacks a migration); `.github/workflows/keep-alive.yml` calls it at 05:17 and 17:17 UTC so the Supabase Free project does not pause. `/healthz` never touches the database.

## Roadmap

[`docs/roadmap.md`](docs/roadmap.md) is the only list of what to build and in which order (agreed 2026-12-26). Read it before starting or proposing a slice. "Phase N" in older ADRs refers to the list it replaced.

Each slice ends deployed or runnable, with tests, an ADR, and interview notes. He can start applying after slice 5.

For the slices in that file, Hamza delegated the decisions to the agent on 2026-12-26: accepting criteria, commits, pushes, pull requests, merges, and migrations need no approval. ADRs name the agent as the one who decided, for his later review. Ask him only for what needs his accounts or costs money.

## Working agreement: agentic AI workflow

Claude writes the code. Hamza steers, reviews, and must be able to explain every part in an interview. He will say openly that he built it with an AI coding agent, so the workflow itself is part of what the project demonstrates.

Loop engineering, for each feature or slice. Each step runs through the `mattpocock-skills` skill named in it (decided 2026-11-21):

1. **Spec** (`grilling`, `domain-modeling`). Goal and checkable acceptance criteria; grill the plan until no branch is open; new domain terms go in `GLOSSARY.md`. Done when Hamza accepts the criteria.
2. **Research** (`research`), when the slice rests on a rule or tool fact not yet in `docs/domain/` or an ADR. Done when every claim has a primary source in the repo.
3. **Design** (`codebase-design`; `prototype` for an unproven tool or state model). Plan mode for anything non-trivial; choices recorded.
4. **Implement** (`tdd`). Red, green, refactor in small steps. Done when every acceptance criterion has a passing test.
5. **Verify.** Tests, linters, codegen drift, and a mutation check of each rule; show the proof. A red result goes to `diagnosing-bugs`.
6. **Review** (`mattpocock-skills:code-review`: Standards, and Spec against the slice's ADR criteria). Fix, then back to step 5, until both axes are clean.
7. **Explain** (`domain-modeling`). ADR, glossary, interview notes, `docs/ai-workflow.md`.
8. **Ship.** Commit or PR through CI, only when he asks; `pr` writes a PR body. Steps only he can perform (dashboards, secrets, accounts) go through `wizard`.

Editing this file or any agent-facing document: `writing-for-agents`.

Parallel work: once the contracts are fixed (OpenAPI spec, database schema, webhook payloads), the Go API and the demo can run as separate sessions in separate git worktrees. Never let two sessions edit the same files.

Documentation that must stay current:

- `docs/adr/NNNN-title.md`: each significant decision, with context, options, decision, and consequences.
- `docs/domain/`: Japanese and German invoice rules, each with its primary source.
- `docs/interview-notes/slice-N.md`: likely interview questions on that slice and clear answers in plain language (`phase-0.md` and `phase-1.md` cover the work before the roadmap).
- `docs/ai-workflow.md`: how the AI agent was used, what humans decided, and how quality was checked (tests, CI, reviews). This is honest material for the "you used AI?" interview question.

Interview prep is paused (decided 2026-11-22): the design quiz (`grilling` on Hamza: why this, what fails if X goes down, how it scales) runs only when he asks. Keep writing each slice's interview notes so the material is ready.

He still practices live coding (LeetCode easy/medium in Go or Python) on his own. Live interview rounds are usually without AI.

## Conventions

- Commit messages: English, technical, conventional style (`feat:`, `fix:`, `chore:`…). **Never add a `Co-Authored-By: Claude` trailer** (owner's standing rule).
- Commit or push only when he asks.
- Prefer boring, well-known tools over novelty unless an ADR justifies the choice.
