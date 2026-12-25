# 0018. Run the tests without Docker, and let /readyz catch a missing migration

- **Status:** Accepted
- **Date:** 2026-12-26
- **Decided by:** Hamza Pratama (owner) decided to stop using Docker on his machine and left the design to the AI coding agent, which chose W1–W5.

## Context

The database and Storage tests needed the Supabase local stack, which runs in Docker Desktop. Hamza does not want Docker on his machine. Without it, 83 of 140 tests skipped locally.

Two other facts came out of the project evaluation on 2026-12-26 ([evaluation](../research/2026-12-26-project-evaluation.md)):

- Production lacked migration `20261123120000` for a month while the deployed code needed it. Issuing sends to the `render_pdf` queue, which that migration creates. Nothing reported the gap.
- `govulncheck` found five vulnerabilities in Go 1.27.3's standard library that this code reaches. All are fixed in Go 1.27.5 ([release history][go-release]).

## Options for the tests

**A. The hosted Supabase project.** No local setup. But it is the live API's database: issued documents cannot be deleted by design, one test empties the queue and removes the Vault secrets, and every query takes about 260 ms from the owner's machine. Both free project slots are in use, so there is no second one.

**B. Native Postgres with stand-ins for what only Supabase has.** Fast and offline. The stand-ins can differ from the real thing.

**C. CI only.** No local setup, but four to five minutes per try.

## Decision

- **W1. Option B locally, the real stack in CI.** `scripts/local-db.sh` creates a Postgres 17 cluster under `apps/api/.bin/pg` and applies every migration. CI still runs the same tests on `supabase start` and decides whether a change ships.
- **W2. Real where it matters.** `pgmq` is the real extension code (v1.5.1, PostgreSQL License), installed from its SQL file and checked against its SHA-256. `postgres` is not a superuser, as on Supabase, so a missing grant shows up locally too. `pg_cron`, `pg_net`, Vault, and the Storage table are stand-ins that record what they are asked to do ([supabase-stand-ins.sql](../../scripts/local-db/supabase-stand-ins.sql)).
- **W3. An in-memory file store when `TEST_S3_*` is not set.** This amends ADR 0017, D7 for local runs only. It does not check signatures, so the test of access control still needs the real Storage and runs in CI. In CI the in-memory store is never used.
- **W4. `/readyz` compares schema versions.** `go generate` writes the newest migration's version into the binary. `/readyz` asks `app.schema_version()` and answers `503` when the database is older. A newer database is fine, because migrations are pushed before the code that needs them. The keep-alive workflow calls `/readyz` twice a day, so a missing migration sends an email within a day (ADR 0013).
- **W5. `govulncheck` in CI.** It fails the build only for vulnerabilities in code this module calls. The Go version follows the latest patch release.

## Consequences

**Positive**

- Without Docker, 3 tests skip locally: the real extensions, the real Storage's signatures, and the PDF samples for veraPDF. The full run takes under a minute and a half.
- A deployed API whose database lacks a migration is no longer reported as healthy.

**Negative, and how we handle it**

- **A stand-in can accept what Supabase refuses.** Example: the bucket's list of MIME types is stored but not enforced. CI covers it.
- **CI can turn red without a change of ours** when a new vulnerability is published. That is wanted: the fix is usually a patch release.
- **`/readyz` reports a missing migration after the deployment, not before.** Blocking the deployment would need the database password in GitHub, which is a larger risk for this project.
- **The local script needs the PostgreSQL 17 binaries.** On Windows, `scoop install postgresql17`.

[go-release]: https://go.dev/doc/devel/release
