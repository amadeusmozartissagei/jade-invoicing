# How the AI coding agent is used

This project is built with an AI coding agent (Claude Code). The agent writes code and documentation and does research. The owner, Hamza Pratama, sets the goals, makes the decisions, reviews the work, and must be able to explain every part.

This file records what the agent did, what the human decided, and how the work was checked. Add an entry for each significant decision or slice.

## How each slice is reviewed

One model playing several roles is not an independent review, so the review steps are separated by who or what does them:

1. **Self-review by the authoring session.** Re-check every factual claim against its source, test cheap assumptions, and walk through the checklists below. Useful, but not independent.
2. **Tests and linters in CI.** The only check that does not depend on anyone's judgement.
3. **`/code-review`** on the diff before each commit or PR, run as a separate review pass rather than by the session that wrote the code.
4. **`/security-review`** on any slice that touches authentication, API keys, tenant isolation, webhooks, or personal data.
5. **Owner review.** Hamza reads the diff and must be able to explain it; once development is done he is quizzed on the design of every phase (moved from end-of-phase quizzes on 2026-11-02, to keep the focus on building).

Parallel work runs in separate git worktrees, one session per set of files.

An AI reviewing AI-written code can share its blind spots. Steps 2 and 5 are the checks that do not come from the model.

### Checklists

**Security**

- Every endpoint authenticates, and every query that reads tenant data runs inside a transaction that sets the tenant, so RLS applies.
- SQL values only go through parameters; no SQL is built from strings.
- No secrets in code, logs, URLs, or error messages; secrets come from the environment.
- Signatures (webhook HMAC, API keys) are compared in constant time; API keys are stored hashed.
- Input is validated at the API boundary; error responses do not leak internals.
- Personal data is kept to what the feature needs and is marked for later encryption and retention rules.

**Database**

- The change is a migration in `supabase/migrations/`, never a dashboard edit.
- New tables have RLS enabled and a policy; constraints (`not null`, `check`, foreign keys) encode the invariants.
- Issued invoices cannot be changed, enforced in the database, not only in Go.
- Concurrent writes (invoice numbering, status changes) have a stated locking strategy and a test.
- New queries have the indexes they need, and work through the transaction pooler.
- Money is never stored or computed as a float.

**QA**

- Every acceptance criterion has a test.
- Tax and rounding tests cover boundaries (exact half cents and yen, zero, multiple rates, credit notes) and cite the rule they check.
- Retries and duplicate requests are tested for idempotency.
- Test data is synthetic: no real companies, tax numbers, or people.

**Docs**

- Regulatory claims link a primary source; decisions have an ADR; `docs/interview-notes/` covers the slice.

## Decision log

### 2026-11-01: Pivot from e-KYC to invoicing (ADR 0001)

- **What the agent did.** It summarised the original project rationale, proposed a free-tier stack, compared domains, and checked the current free-tier limits of Vercel, Supabase, and Hugging Face against their official documentation.
- **What the human decided.** Hamza added the constraint that the deployment must be fully free. He also questioned whether e-KYC was still the right domain under that constraint, and chose the invoicing platform.
- **How it was checked.** The agent first claimed, from memory, that Hugging Face Spaces could host the Python worker for free. When asked to verify, it found in the official documentation that Docker Spaces now require a paid plan, and it corrected the claim. Every limit in ADR 0001 links to its source, and facts that could not be confirmed (for example, whether Supabase Free includes `pgmq` and `pg_cron`) are marked as open items for a spike.
- **Lesson.** Free-tier limits and platform policies change often. The agent's memory is not a source; official documentation with a retrieval date is.

### 2026-11-01: Domain research (docs/domain/)

- **What the agent did.** It read primary sources (NTA publications and Q&A, German statutes on gesetze-im-internet.de, KoSIT and FeRD pages, the GDPR) and wrote one note per topic, with a source for each claim and a list of design implications.
- **What the human decided.** Hamza chose to do the regulatory research before the free-tier spike.
- **How it was checked.** Page references to NTA PDFs were matched to the extracted text page by page. Claims the agent could not source were removed or moved to "open questions". The BMF website blocked automated access with a bot check. The agent did not try to pass the check; it read the BMF letter from a Wayback Machine snapshot instead, recorded the snapshot URL and SHA-256, and replaced the claims that had relied on a secondary summary (IHK Köln) with citations to the letter. One of those secondary claims was imprecise and was corrected.

### 2026-11-01: Reading the BMF letters

- **What the agent did.** It found a copy of the 2024 BMF letter hosted by a public-law chamber and recorded its SHA-256, and it found that a third BMF letter (15 Oct 2026) exists. It added both to the German domain note.
- **Where it stopped.** The BMF website shows a bot check. The agent did not click through it. One attempt to download the 2026 letter directly from the BMF site was blocked by the agent's own permission system as possible bot-check circumvention, and the agent stopped trying. The owner downloads such documents by hand.
- **Follow-up.** Hamza downloaded the 2026 letter by hand. The agent read it in full, replaced the secondary summary with citations to the letter, and recorded the file's SHA-256.
- **Mapping table.** The agent downloaded the KoSIT/FeRD mapping table (mandatory items to EN 16931 fields), checked the text extraction against the rendered pages where the columns had been mixed up, and summarised it in its own words in `docs/domain/germany-en16931-mapping.md`. The BMF letter PDF was moved into `docs/domain/sources/` at Hamza's request; the KoSIT/FeRD PDF was not copied, because it is copyrighted by its publishers.

### 2026-11-01: Free-tier spike (ADR 0003)

- **What the agent did.** It wrote the throwaway spike (Go functions, a small SQL runner, cron and queue SQL), deployed it to Vercel, ran the measurements, cleaned up the cron job and test queue, and wrote ADR 0003.
- **What the human decided.** Hamza approved the spike spec, created the Supabase and Vercel accounts, ran every login and `supabase link`, and put the database connection string into `.env.local` himself. The agent never saw the password: the SQL runner and the Vercel env setup read `.env.local` without printing it, and the spike token was generated straight into that file.
- **How it was checked.** Each acceptance criterion was tested against the live services: extension versions queried from the database, queue round trip, HTTP 401 without a token, cron run history, `pg_net` response codes, and end-to-end lag. What was not measured (cold start, Active CPU per call) is stated as such in the ADR.

### 2026-11-01: Layout, Go stack, and PDF engine (ADRs 0004 to 0006)

- **What the agent did.** It wrote the ADR template, checked the current Vercel Go runtime, Services, monorepo, and limits pages, and the Typst, `sqlc`, `oapi-codegen`, and `go-pdf/fpdf` pages, then put the options to the owner with a recommendation for each.
- **What the human decided.** Hamza chose all four: `apps/api` and `apps/dashboard` as two Vercel projects (not the Services beta), standard library routing, `pgx` with `sqlc`, and Typst for PDFs subject to a spike.
- **How it was checked.** The research changed the plan: the spike had assumed one Vercel function per Go file, but the Go runtime now runs a whole HTTP server, so the API becomes one server. Facts are linked with the date they were checked. What is not proven (Typst running on Vercel, the ZUGFeRD XMP block) is stated in ADR 0006, which stays Proposed until a spike passes.
- **Review before commit.** Hamza asked the agent to review its own drafts instead of handing him a checklist. This was a self-review, not an independent one. The agent re-checked each claim against its source and found: an unsourced statement about a PDF library's license (removed); imprecise wording about Go `embed` and Vercel build skipping (fixed); and, while reading the `pgx` source to confirm how simple protocol handles parameters, that `pgx` recommends a different mode (`QueryExecModeExec`) that also avoids named prepared statements. It tested that mode against the live pooler with read-only queries before changing ADR 0005, which now uses it with the simple protocol as fallback. The lesson: reading the library's own source during review turned up a better option than the one the spike had settled on.

### 2026-11-01: Review process and the BMF FAQ

- **Review process.** Hamza had asked about prompting the agent as a "team" of role-played specialists. The agent advised against it: one model with persona labels gives no independent review, and a fixed sequence of roles puts QA and security last. Hamza agreed to the alternative, recorded above under "How each slice is reviewed": role checklists that are applied to every slice, plus review steps that do not come from the authoring session (CI, `/code-review`, `/security-review`, and his own review).
- **BMF FAQ.** Hamza saved the BMF FAQ page as a PDF by hand, because the site blocks automated tools. The agent read all 12 pages and added only the points the letters did not already cover to `docs/domain/germany-e-invoicing.md`, cited by question number. It also checked a vendor blog's claim that the FAQ revision made PDF invoices newly invalid, and found that the FAQ says no such thing.

### 2026-11-01: EN 16931 calculation rules and the data model draft

- **What the agent did.** It closed the open gap on EN 16931 calculation rules by reading the business rules in CEN's published validation artefacts and KoSIT's XRechnung rules (both open source, files hashed), and wrote `docs/domain/germany-en16931-calculation.md`. It then drafted the data model and schema spec in `docs/design/data-model.md`, with nine decisions (D1 to D9) put to the owner, each with a recommendation.
- **What the human decided.** Hamza accepted the recommendation for all nine decisions, recorded in ADR 0007. The agent then read the NTA's full invoice Q&A to settle the open question on Japanese corrections: the NTA expects a corrected invoice that shows its link to the original, so "void and issue a new invoice" is not enough. That became a new proposal, D10 (offer corrected invoices in phase 1), which he also accepted.
- **How it was checked.** Reading the validator's test expressions, not only the rule texts, showed that the CEN rule for the VAT amount accepts a deviation of up to one whole currency unit, while German law requires the exact cent. The spec therefore requires the platform's own tests to assert exact amounts. In self-review the agent removed an unsourced example (a past German rate change), replaced a shaky legal argument for D4 with one the domain notes support, found that a `check` constraint cannot validate currency decimals on child tables (moved to the parent-reading trigger), and turned an assumption about Supabase's default grants into a test.

### 2026-11-01: API and webhook contract (ADRs 0008 and 0009)

- **What the agent did.** It read the current standards (RFC 9457 problem details, the IETF Idempotency-Key draft -08, the Standard Webhooks specification, and the `oapi-codegen` releases) and drafted `docs/design/api.md`: conventions, errors, idempotency, draft concurrency, pagination, the phase 1 endpoint list, and webhook signing, payload, and retries, with thirteen decisions (A1 to A8, W1 to W5) put to the owner, each with a recommendation.
- **What the human decided.** Hamza accepted the recommendation for all thirteen decisions, recorded in ADR 0008 (A1 to A8) and ADR 0009 (W1 to W5). The agent then wrote `openapi/openapi.yaml` and `docs/api/errors.md` and applied the resulting changes to the data model.
- **How the contract was checked.** The spec passes `redocly lint` with the recommended rules. The agent generated strict `net/http` server code from it with `oapi-codegen` in a throwaway module and compiled it. That run found two problems that reading the docs had not: schemas used only by the `webhooks` section were pruned, which broke the build, and plain pointers cannot tell an absent field from `null`, which JSON Merge Patch needs. Both are fixed by generator settings, now recorded in the design document and ADR 0008, and the second has a test. Re-reading the Idempotency-Key draft also showed that the header value is a quoted Structured Field string, so the spec accepts both the quoted and the bare form.
- **How the design was checked.** The idempotency design relies on a transaction-scoped advisory lock to answer concurrent repeats with `409`. Before writing it down, the agent tested that lock through the Supabase transaction pooler with `pgx` exec mode (a second transaction is refused while the first holds it, and gets it after commit). The claim in ADR 0005 that `oapi-codegen` supports OpenAPI 3.1 was confirmed: support arrived in v2.8.0, and the two releases after it fix code-injection issues in generation, so the spec sets v2.8.2 as the minimum. In self-review the agent found that replaying stored responses would have kept plaintext API keys and webhook secrets in `idempotency_keys` for 24 hours, and changed the design to redact them; it also corrected a sentence that attributed a 5-minute replay tolerance to the webhook spec, which sets no value.
- **Three details delegated to the agent.** Reviewing the diff, Hamza asked the agent to decide three points it had flagged (the GitHub URL in error `type`, rejecting unknown request fields, and the line between `409` and `422`), on condition that each was the best-supported option. Checking the primary texts changed two of them. RFC 9457 makes `type`, not an extension member, the identifier clients must use, so the docs that told clients to branch on `code` were wrong: `type` is now a frozen identifier and `code` its short form, and each type now has the documented title the RFC requires. RFC 9110 defines `422` by the request content, and `POST /issue` has none, so an incomplete draft or an over-large credit note is now `409`. Rejecting unknown fields was kept, with Zalando's guideline 109 as the source.

### 2026-11-02: API skeleton, CI, and the Vercel project (ADR 0010)

- **What the agent did.** It checked the machine's toolchain (Go 1.27.3, Supabase CLI, no Docker), put four scope questions to the owner, then wrote the Go skeleton in `apps/api`: code generated from the contract, a `net/http` server with request IDs, panic recovery, logging, a body limit, and problem-details responses for unmatched routes, a `pgx` pool in exec mode, and tests. It wrote the CI workflow, created and deployed the Vercel project `jade-invoicing-api`, and drafted ADR 0010 and the phase 0 interview notes.
- **What the human decided.** Hamza chose Docker Desktop for the local stack (he installs it), moved the schema migration to its own step, deferred the dashboard scaffold, and asked for the skeleton to be deployed now. The agent chose the validation library, the linters, and the CI layout and recorded them in ADR 0010 with their alternatives, for him to review.
- **How it was checked.** Both candidate validators were run against the real contract before choosing; that spike found that both report valid fields as unknown when a body has another error, which is now a rule for the phase 1 validation layer. The contract tests have a self-test that a broken response is rejected, and a test ties each problem type in Go to its entry in `docs/api/errors.md`. The deployment proved that Vercel builds Go 1.27.3 from `go.mod` and serves from `fra1`. The database smoke tests passed against the Supabase transaction pooler. `golangci-lint`, `actionlint`, and `redocly lint` report no issues. In self-review the agent removed a `.gitignore` that the Vercel CLI added inside `apps/api` (the root one already covers it), and checked in the Vercel API spec that the project's `createDeployments: disabled` setting concerns GitHub Deployment objects, not builds.
- **First CI run (2026-11-02, `0cb41bd`).** All three jobs passed on the first run. The log shows `supabase db start` applying the migration and the database tests running, not skipped; the push also deployed through the Git integration.
- **Local stack (2026-11-02).** After Hamza installed Docker Desktop, `supabase db start` failed: Windows refused port 54322 because Hyper-V and WSL had reserved 54254 to 54353 out of the dynamic port range (49152 to 65535), where all of the CLI's default ports sit. The agent moved every local Supabase port from 543xx to 443xx, outside that range, so the fix needs no admin rights and survives reboots; CI and the README use the new port. The local database then started with the migration applied, and both database tests passed against it.

### 2026-11-02: Schema migration, acceptance tests, and `sqlc` (ADR 0011)

- **What the agent did.** Before writing SQL it checked the four facts the data model had left open. Locally and with read-only queries on the project: default privileges, event triggers, and `pgmq`'s function security. With the owner's go-ahead it also ran a short test on the project itself: a temporary role created, used through the transaction pooler, and dropped. It then wrote four migrations (role and helpers, tables, invariant triggers, RLS and grants), set up `sqlc` with the first queries (API key lookup and touch, the current tenant, the three numbering steps of issue), added `db.InTenantTx`, and wrote one test per acceptance criterion plus tests for the queue grants, decimal rounding, and exec-mode round trips.
- **What the human decided.** Hamza approved the probe on the live project, chose `shopspring/decimal`, and chose to keep `jade_api`'s password out of the migrations. The agent chose plain `numeric` for money, the trigger error codes, and installing `sqlc` as a pinned binary, and recorded them in ADR 0011 with their alternatives.
- **How it was checked.** Three assumptions failed when tested, and the migration changed each time. A per-schema `ALTER DEFAULT PRIVILEGES` did not remove `PUBLIC`'s right to execute functions; a catalog query showed it. `pgmq.archive` needs `SELECT` on the archive table, not only `INSERT`; a smoke test showed it. `numeric(18,2)` rounds `1.001` to `1.00` without an error, which contradicted the "rejected, not rounded" rule in the interview notes. All tests passed on the second run, so the agent then broke each invariant on purpose (ten cases, from disabling a trigger to making the key lookup `security invoker`) and confirmed that the matching test failed each time. The suite passed three runs in a row afterwards, and `golangci-lint` and `actionlint` report no issues. Not yet checked: the schema on the Supabase project itself, and the tests through the pooler. Both wait for the migrations to be pushed.
- **Review pass.** `/code-review` (high) on the uncommitted diff reported nine findings. Fixed: a nil dereference in a test, a comment (and ADR 0005) that still said exec mode takes parameter types from Go values, criterion 9 not covering the queue tables, `TouchAPIKey` moving `updated_at`, duplicated fixture logic, and a migration missing the blanket `REVOKE`. Left for later, with reasons in ADR 0011: per-row parent lookups in the child trigger (fine at 500 lines; revisit if draft writes get slow), a global default-privilege revoke instead of one per migration (needs checking against Supabase's own schemas first), and write-rejection tests for every table (the catalog check covers the policy on each).
- **A mistake during the fixes.** The agent ran `git checkout --` on a new test file that had only been marked intent-to-add, which restored the empty index version and wiped the file. Nothing had been committed, so it was rewritten from the session's copy, and the mutation checks were run again on the rewritten tests (all failed when broken, all passed after a reset). Lesson: never use `git checkout --` to undo an edit on a file that has no committed version.
- **Security review.** The `/security-review` command could not run on uncommitted work (it diffs against `origin/HEAD`), so the agent reviewed the working tree itself against the security checklist; this is a self-review, not an independent one. Catalog queries showed no `security definer` functions in `pgmq` and a fixed `search_path` on every function in `app`. Two real findings: `jade_api` could update every column of `api_keys` (replace a hash, un-revoke a key) and of `number_series` (skip invoice numbers). Both now have column-level grants plus guard triggers, with a test that fails when either guard is removed. Two notes went into ADR 0011: RLS does not stop SQL injection, since the role sets its own tenant, and the webhook sender must block private addresses (SSRF).
- **Schema on the project (2026-11-02).** Hamza left the order to the agent. It checked that the project had no `app` schema, role, or queue, ran `supabase db push --dry-run`, then pushed. It generated `jade_api`'s password straight into the ignored `.env.local` without printing it and sent the server only a SCRAM verifier computed locally, so the plaintext never reached a statement log. Read-only checks then confirmed the role, RLS, and criterion 9 on the project itself.

### 2026-11-02: Phase 1 slice 7a: tenants, API key auth, request validation (ADR 0012)

- **What the agent did.** It read the design documents and ADRs, proposed the slice with nine acceptance criteria, and put three questions to the owner. After he approved the plan in plan mode, it wrote:
  - the key package
  - the admin command
  - the authentication and transaction middleware
  - the run-time validation layer (embedded contract, field-error mapping)
  - `GET /v1/tenant` and `GET`/`PUT /v1/seller-profile`
  - unit, database, and contract tests
- **What the human decided.** Hamza chose base32 keys, put the seller-profile endpoints into the slice (so validation is tested on the real `allOf` + `unevaluatedProperties` schema), and chose that a missing database URL keeps `/healthz` up while `/v1` answers `500`. The agent made the remaining choices and recorded them in ADR 0012 with alternatives, for his review: buffering responses until commit, validating after authentication, embedding a generated copy of the spec, and finding unknown fields by walking the schema.
- **How it was checked.**
  - The validator's real output was probed first. That showed the false positive, the escaped instance paths, the two failures for nullable `oneOf`, and that `required` names exist only in message text; the mapping was written against that output.
  - All tests passed on the first full run, so the agent removed each check on purpose: hash compare, expiry, revocation, suspension, rollback on `4xx`, commit-before-send, and the unknown-field fix. Each removal failed its test.
  - Lint found CRLF line endings that the agent's own scripted edits had introduced on Windows; they were fixed.
  - An end-to-end run against the local stack, with the server logged in as `jade_api`, found that timestamps came back in the machine's `+07:00` zone instead of UTC. That is fixed, and a test checks it.
- **Review pass.** `/code-review` (high) reported eight findings. Seven were fixed:
  - detail truncation that could split a UTF-8 character
  - a null-branch filter that matched display text
  - no deadline on database work
  - an ignored write error when printing the key
  - the contract parse on the first request
  - Go type names in a parameter error
  - two unused fields

  One was left for later (the store tests' fixture duplicates the admin insert; noted in ADR 0012).
- **Security review.** It was again done by the agent on the working tree, because the command needs a committed diff; this is a self-review, not an independent one. Checks:
  - SQL is parameter-only.
  - The key and the database URL never reach logs. pgx redacts passwords from URL parse errors only on a best-effort basis, so the server now prints a fixed message instead.
  - Responses do not reveal which keys exist.
  - Validation runs only after authentication.
  - Go's regex engine is linear-time.

  Open, in ADR 0012: unauthenticated lookups cost one query each until rate limiting in phase 4.
- **Production database URL (2026-11-02).**
  - With Hamza's go-ahead, the agent set `JADE_API_DATABASE_URL` on the Vercel project for Production only, as a sensitive variable, sent through stdin so the value never appeared in output.
  - Its own `vercel redeploy` was blocked by the session's permission classifier (production deploy), and it did not try another route.
  - Hamza's redeploys were then canceled. The build log showed why: the Ignored Build Step compares the commit with the last deployed one, and a redeploy is the same commit, so the step always said "skip". The agent changed the command to build when the commits match. The fix lives in `apps/api`, so its own push rebuilds production with the variable.

### 2026-11-10: Supabase pause and the keep-alive (ADR 0013)

- **What happened.** At the start of the session Hamza noticed the Supabase project was paused. The agent confirmed it with `supabase projects list` (`INACTIVE`) and restored it through the Management API, using the CLI's stored login without printing it, because the CLI has no restore command. It then checked the live API (`/v1/tenant` reached the database again) and the remote migration list.
- **What the human decided.** Hamza chose to add the keep-alive before the next phase 1 slice.
- **What the agent decided, for his review.** It noticed that the planned target, `/healthz`, never touches the database and so would not keep the project awake. Supabase's docs say only "user database activity" counts. It added `/readyz`, which runs one query as `jade_api`, and a GitHub Actions schedule twice a day that calls it, and recorded the alternatives (`pg_cron`, Vercel cron) in ADR 0013.
- **Checks.** Four tests cover `/readyz`: database reachable, not configured, closed pool, and a server that accepts connections but never answers. With the timeout removed on purpose, the last test failed. The full test suite and `golangci-lint` pass locally (`-race` runs only in CI, because it needs cgo on Windows), and `actionlint` passes on both workflows.
- **Review pass.** `/code-review` (high) reported two findings. The missing timeout test was added. The other, that public `/readyz` calls can occupy the small pool while the database hangs, was left for phase 4 rate limiting and is noted in ADR 0013.


### 2026-11-10: Phase 1 slice 7b: customers and idempotency keys (ADR 0014)

- **What the agent did.** It read the contract, the design documents, and ADRs 0008, 0011, and 0012, then proposed the slice: 15 acceptance criteria and seven open questions, each with a recommendation. After Hamza agreed, it wrote:
  - a migration (`response_headers`, and a daily cleanup job)
  - `sqlc` queries
  - a generic idempotency middleware for every `POST`
  - the four customer operations
  - a test for every criterion
- **What the human decided.** Hamza accepted all seven recommendations:
  - idempotency runs before validation
  - replayed headers are stored
  - the 24-hour lifetime has a `pg_cron` cleanup
  - fingerprint and lock as designed
  - no personal data in logs
  - audit rows with field names only
  - no `If-Match` on customers
- **How it was checked.**
  - The first run found that `jsonb` parameters sent as `[]byte` are rejected in pgx's exec mode; the queries now cast from text.
  - The contract test caught a contract gap: a malformed UUID gets `400`, but six `{id}` operations did not declare it. The responses were added.
  - Each rule was then broken on purpose (lock, fingerprint, storing only `2xx`, expiry, replayed headers, cursor filter, no-op patch, audit values, `not_allowed`), and each change failed its test. The first fingerprint mutation did not compile and so proved nothing; it was redone.
- **Review pass.** `/code-review` (high) reported seven findings. Five were fixed:
  - API-key "last used" updates serialized concurrent requests of one key, so the promised immediate `409` became a wait. Fixed with `skip locked`, with a test.
  - A replay skipped the `Content-Type` check. The body checks are now shared.
  - Duplicated body-reading code.
  - Duplicated merge closures.
  - An unclear `not_allowed` detail for array elements.

  Two were left and noted in ADR 0014: double buffering, and a concurrency test that cannot force a `409`.


### 2026-11-21: Phase 1 slice 7c: invoice drafts and the tax engine (ADR 0015)

- **What the agent did.** At the start of the session it re-read the project's purpose and progress, and checked that the roadmap still fits. Phase 1 slices (c) to (g) remain the right order, and the keep-alive has run green twice a day since 10 November. It then wrote:
  - the tax engine `internal/invoicecalc`
  - `sqlc` queries for invoices
  - the five draft operations (create, read, list, merge-patch with `If-Match`, delete)
  - a test for each of eight acceptance criteria
  - ADR 0015
- **What the human decided.** Hamza set a standing working habit for this session: "loop engineering", meaning verify, review, fix, and verify again until clean before reporting. The design came from ADRs 0007 and 0008, which he had accepted. The choices those ADRs left open were made by the agent and are recorded in ADR 0015 as Proposed, for his review.
- **How it was checked.**
  - **Oracle test.** The tax engine is checked against an independent `math/big` implementation on 2,000 random invoices.
  - **Mutation checks.** Rules were broken on purpose, 4 in the engine and 12 in the handlers, and every change failed a test. One mutation did not compile at first and was redone. A second showed that a `prepaid_amount` patch had no test, so one was added.
  - **What the first test run found.** pgx's exec mode cannot encode `[]uuid.UUID`, so the queries now take `text[]`. A test helper read the response body twice.
  - **Toolchain limits.** `sqlc` could not analyse a multi-argument `unnest`, so the inserts use `jsonb_to_recordset`. The race detector needs a C compiler, which this Windows machine lacks; CI runs `-race`.
- **Review pass.** `/code-review` (high) reported seven findings. Six were fixed, each with a test and a mutation check:
  - Rate errors pointed into lines that were not in the `PATCH` body, and a no-op `PATCH` was still checked.
  - The German `-` buyer reference was also applied to Japanese drafts.
  - A lone `supply_period_start` was ignored for rate validity.
  - Empty pages ran four queries.
  - A duplicated pointer comparison.
  - Hand-built `If-Match` routes.

  One was kept on purpose and noted in ADR 0015: write responses re-read from the database.


### 2026-11-21: Phase 1 slice 7d: issue, void, correct, and the outbox (ADR 0016)

- **What the agent did.** In the same session as slice 7c, after Hamza said to go on ("Gas slice (d)"), it wrote:
  - queries for locking, credit totals, parties, status changes, and events
  - the issue transaction, shared by issue, credit notes, corrections, and void
  - the completeness rules per jurisdiction, each with its legal source
  - retention dates
  - the outbox fan-out
  - nine acceptance criteria with tests, and ADR 0016
- **What the human decided.** The design came from ADRs 0007, 0008, and 0009, which he had accepted. The open choices are recorded in ADR 0016 as Proposed, for his review: completeness limited to the legal items, void mirroring the original's rounding and parties, and the hand-written fan-out query.
- **How it was checked.**
  - **What the first run found.** `pgmq.send` is set-returning and cannot sit inside `count()`; it is now called through a lateral join.
  - **Event order.** A test expected the wrong order of events: events of one transaction share a timestamp. The expectation was fixed, not the code.
  - **Mutation checks.** 20 in total.
    - Two did not compile and one did not match its target. All three were redone.
    - One survived: void's own credit-note check was redundant with the issue rule. It was removed.
- **Review pass.** `/code-review` (high) reported five findings. Four were fixed, each with a test and a mutation check:
  - `issue` refused an empty body sent with a JSON `Content-Type`. The first fix changed behaviour elsewhere: an empty `PUT` became `422` instead of `400`. An existing test caught it, and the final fix asks the contract whether the operation has a body.
  - An empty `vat_id` passed the "VAT ID or tax number" check.
  - `invoice_incomplete` was built by overwriting another problem's fields.
  - Each issue loaded the invoice twice.

  One was kept on purpose and noted in ADR 0016: void computes line amounts twice.


### 2026-11-21: The loop now runs on the `mattpocock-skills` plugin

- **What the human decided.** Hamza installed the `mattpocock-skills` plugin (from `claude-plugins-official`) and asked for it to be fully integrated into the project's workflow. He cancelled two earlier agreements that conflicted with it:
  - **Design quizzes.** Before, they were held back until development was done. Now they run per slice with `grilling`: on the plan at the Spec step, and on Hamza after the slice is explained. Phase 0 and phase 1 slices (a) to (d) are a backlog.
  - **Review.** The built-in `/code-review` is replaced by the plugin's `code-review`. It reviews two axes in parallel: Standards (the repository's rules) and Spec (the slice's acceptance criteria in its ADR).
- **What the agent did.** It mapped each step of the loop in `CLAUDE.md` to the skill that runs it:
  - `grilling` and `domain-modeling` for the spec
  - `research` for unsourced facts
  - `codebase-design` and `prototype` for the design
  - `tdd` for the implementation
  - `diagnosing-bugs` when verification is red
  - `code-review` for the review
  - `domain-modeling` again for ADRs and a new glossary
  - `pr` and `wizard` for shipping

  It wrote the change with the plugin's `writing-for-agents` skill. `CLAUDE.md` is loaded in every session, so each step is one line naming its skill and its completion criterion, and the loop is written in one place only.
- **Update, 2026-11-22.** Hamza paused interview prep: the design quiz now runs only when he asks, so the agent stopped the backlog quiz after its first round. `grilling` still runs on each slice's plan at the Spec step, because that shapes the code.

### 2026-11-22: Phase 1 slice 7e, first half: spec, research, and the Typst spike (ADR 0006, ADR 0017 draft)

The first slice run through the `mattpocock-skills` loop.

- **Spec (`grilling`).** Three rounds of questions, each with the agent's recommendation. Hamza accepted all of them; they are in ADR 0017. Two moments are worth recording:
  - When Hamza asked whether the backlog quiz was needed for development, the agent answered that it was not, and split `grilling` into two uses: on the plan (development) and on Hamza (interview prep). He paused the second.
  - In the second round, the agent turned down a researcher's suggestion of two German credit-note titles. The same research recommended deriving the title from the type code, and both cases share code 381.
- **Glossary (`domain-modeling`).** The agent created `GLOSSARY.md` with 28 terms. It raised one conflict with the code: "invoice" means one document type in the glossary, but the API resource `/v1/invoices` holds all three. Hamza decided to keep the API and note the difference in the glossary.
- **Research (`research`).** Two background agents read primary sources:
  - one on German document titles, now in `docs/domain/germany-e-invoicing.md`
  - one on Supabase Storage, Typst, and Vercel, now in `docs/research/2026-11-22-pdf-storage-and-typst.md`

  The first corrected the brief: the self-billing rule is § 14 Abs. 2 Satz 5 UStG, not Satz 2. Both listed what they could not confirm. The BMF handbook site blocked automated access, which is now a gap in `docs/domain/README.md`.
- **Spike (`prototype`).** A throwaway Vercel project, approved by Hamza and deleted afterwards. Code on branch `spike/typst-vercel`. All four ADR 0006 criteria passed, including veraPDF PDF/A-3b.
  - **Three unconfirmed points answered by trying:** the Go preset ignores `installCommand`; `functions.includeFiles` only applies to an `api/` directory; `buildCommand` replaces the preset's `go build`. That led to `go:embed`.
  - **A measurement error the agent caught itself.** A Linux build came out at 20 MB, too small. Git Bash on Windows had silently treated `typst` as `typst.exe`, so the copy had overwritten the Windows binary and the next step deleted it. Redone in PowerShell: 76 MB.
- **What is left.** Design, acceptance criteria, implementation, review, and ADR 0017's consequences, in the next session (one chat per step).

### 2026-11-23: Phase 1 slice 7e, second half: design, TDD, verify, review (ADR 0017)

- **Design (`codebase-design`).** The agent proposed four modules, each with a small interface:
  - `invoicepdf`: `Render(ctx, Input)`
  - `objstore`: `Put` and `PresignGet`
  - `worker`: a `Drainer`
  - two endpoints

  Hamza made three choices, with the agent's recommendation on each:
  - PDF/A-3b from the start
  - real local Storage in tests instead of a fake
  - `aws-sdk-go-v2`

  He accepted the 11 acceptance criteria.
- **Seams.** The `tdd` skill asks for the test seams to be confirmed before the first test. Hamza cancelled the agent's question dialog, then asked why it had stopped. The agent named the three seams in chat, and he said to continue.
- **Implementation (`tdd`).**
  - **Not always strictly red-first.** For `invoicepdf` and `objstore`, the agent wrote a group of tests and then the code. It did not go one test at a time.
  - **Two bugs found by the first test runs:**
    - Empty lists became JSON `null`, and the template crashed on them.
    - The drain read a failed message twice in one call, so attempts jumped 1, 3, 5.
- **Verify.**
  - Mutation checks: 22 mutations, 20 caught. One survivor showed a test too weak to catch it (fixed). The other could not change behaviour.
  - veraPDF passes on all six sample documents.
  - Lint is clean, and codegen shows no drift.
- **Review (`mattpocock-skills:code-review`).** Two sub-agents ran in parallel.
  - **Standards: no breach of a documented rule, but five real bugs.** Examples:
    - the drain's time budget was only checked per batch
    - full Typst stderr could reach the logs
    - `.gitignore` entries did not match
  - **Spec: gaps against the ADR.** Examples:
    - no test for a crash between upload and insert
    - attempts counted only after handling
    - the Japanese return invoice lacked the original transaction's date, which the domain notes require but the spec had missed

  All were fixed and checked again. The fixes are listed in ADR 0017's consequences.
- **Not done here.** Pushing the migration, the S3 keys, the Vercel env vars, and the Vault secrets. They need Hamza's accounts and go through a `wizard` script. Nothing is committed yet.

### 2026-12-26: Evaluation, new roadmap, and slice 0 (ADR 0018)

- **What Hamza asked for.** Check the plan against the code, research what users of such a system need today, have the plan challenged by two other models, then build it without asking for approval at each step. He also wanted Docker gone from his machine.
- **Evaluation.** The agent compared every document with the code, the live API, and the production database ([evaluation](research/2026-12-26-project-evaluation.md)). The largest find was its own earlier mistake: ADR 0017 said that render messages wait in the production queue, but the migration that creates the queue had never been pushed.
- **The debate.** GPT Astra 6.3 and Gemini Helium got the same brief, read-only access, and no view of each other's answer.
  - Both rejected the order in the agent's draft (tax categories before webhooks) and the multi-page dashboard. The agent changed both.
  - Astra found that a voided Japanese invoice prints the wrong return date and that `GET` can mix two versions of a draft. Both found that the drain counts messages it never started. The agent confirmed each in the code before putting it in the roadmap.
  - One finding was rejected: Helium called an invoice with nothing left to pay being `paid` a defect.
  - In the second round both agreed to the merged roadmap.
- **Slice 0.**
  - 83 tests that needed Docker now run on a native Postgres; 3 still need the real stack and run in CI.
  - The stand-in database has `postgres` without superuser rights, because a superuser would hide missing grants.
  - An existing guard test failed on the new `app.schema_version()`: it lists every function that runs with the owner's rights. The agent added the function to the list, since it reads no tenant data.

### 2026-12-26: Slice 3, first half: the ZUGFeRD file (ADR 0021)

One of several agents that worked at the same time, each in its own worktree with a written brief. The agent made the decisions; Hamza had delegated them.

- **Research.** FeRD gives out the 2.6 specification only after a form with contact data. The agent did not fill it in. It used the public text of an older version and second-hand notes on 2.6, and the domain note says which claim rests on which.
- **Spike.** Typst attaches the XML, Go appends the metadata. The three validators accepted the first complete file, so the spike's code became the package.
- **Files that must fail paid off.** Mustang ended with "valid" and exit code 0 for two of the broken files. The check now reads the verdict of each part.
- **Not strictly test-first.** The tests and the code of `internal/zugferd` were written together. The mutation check covers for that: 35 mutations, and three showed cases the tests lacked. Two more cannot change the result.
- **Review.** By the same agent, on its own diff. No second pair of eyes yet.

### 2026-12-26: Slice 1, correctness and recovery (ADR 0019)

Another of the agents that worked at the same time, in its own worktree with a written brief. The brief named the six defects and what each fix must reach; the agent chose how, wrote the acceptance criteria first, and made the decisions Hamza had delegated.

- **A fix that would have caused a new bug.** Running reads as `repeatable read` is the known answer to mixed versions. It would have made two requests of the same API key fail each other, because every request also recorded the key's use. The agent wrote a test for that case before changing the isolation level.
- **A source changed the design.** The brief asked for the return date on Japanese credit notes. The tax agency's Q&A also says that a return keeps the original's tax rate. The rate check used the credit note's own date, so with the corrected date it would refuse the right rate once food goes from 8% to 1% in April 2027. That rate change turned up in the same search; the rate table does not have it yet, and the ADR lists it as a follow-up.
- **Tests that prove nothing.** Two checks looked fine and were not. A run without the database address skipped every test and reported "ok". The first mutation run counted failures that came from files missing in the copies, not from the mutations; it was stopped and repeated with a baseline that had to pass first.
- **Mutation check.** 33 mutations. One showed a test too weak to notice that a bad argument was accepted. One cannot change the outcome.
- **Review.** By the same agent, on its own diff. No second pair of eyes yet.

### 2026-12-26: Slice 2, XRechnung, and the second half of slice 3 (ADR 0020)

A third agent of the same day, in its own worktree with a written brief. The brief set the goal and named open questions, such as the sign of credit notes; the agent answered them from primary sources and made the decisions Hamza had delegated.

- **The validator as a second opinion.** The cases that the check at issue refuses are also written as files, and KoSIT has to reject each one by the expected rule. Neither the agent nor its tests decide what a valid XRechnung is.
- **The brief was not followed to the letter once.** It asked to refuse every document that cannot become an XRechnung. That would have blocked invoices to private customers without an email address, for whom the law asks no E-Rechnung. The agent limited the refusal to domestic B2B and wrote down why.
- **An old test found a gap in the new code.** A tenant with an empty profile first got the fields of § 14 UStG, and the XRechnung fields only on the next try. The test for "everything is listed at once" failed, and the code was changed, not the test's meaning.
- **A comparison found an old gap.** Reading the XML back from the PDF and looking for its values on the page showed that the page dropped the supply period when a supply date was given too.
- **Interrupted once** by a usage limit. The work continued from the branch and a summary; slice 1 had been merged meanwhile.
- **Mutation check.** 87 mutations. Seven were only caught after a test was added or made stricter, and one showed a condition that could never matter, which was removed. A fault that does not compile proves nothing: six of those were rewritten and run again instead of being counted as caught.
- **Review.** By the same agent, on its own diff. No second pair of eyes yet.

### 2026-12-26: Slice 4, webhooks (ADR 0022)

Built by an agent in its own worktree with a written brief, while another agent built XRechnung. The brief named the seven parts; the agent wrote 17 acceptance criteria first and made the decisions Hamza had delegated.

- **Two agents, one function.** Both slices add a queue, and the database function that asks for a drain had the names of the queues in its body. The agent looked at the other worktree, saw that the later migration would silently remove the earlier one's queue, and made the function ask `pgmq` for its queues.
- **A contract that nothing could fulfil.** The schema of "endpoint created" forbade the secret it requires. The linter and the code generator had accepted it for weeks; the first test with a real response did not.
- **Someone else's code as the judge.** The signatures are checked with the Standard Webhooks library, not with ours.
- **Results that proved nothing, twice.** A first test run without the database address skipped everything and said "ok". One round of the mutation check was thrown away because its unchanged code had failed too, by timing out on a busy computer.
- **Mutation check.** 83 mutations. Two showed tests that were too weak. While preparing the list, the agent also found five rules without a test, which it added, and one check that could not change anything, which it removed.
- **Not strictly test-first.** The tests of the endpoint operations came before the code. The packages for sending and for the drain were written together with their tests.
- **Review.** By the same agent, on its own diff. No second pair of eyes yet.

### 2026-12-26: Slice 6, tax categories (ADR 0024)

Built by an agent in its own worktree with a written brief, after slice 4 had been merged. The brief named the three cases and their order; the agent wrote 19 acceptance criteria and made the decisions Hamza had delegated.

- **Sources changed the design three times.**
  - The Japanese Q&A shows a monthly invoice that crosses the change of rates. The old check looked at the last day only and would have refused it in April 2029.
  - A supply keeps the rules of its own day when a small business loses its status. A yes/no field, the obvious design, would have been wrong every January.
  - The rule that an exempt supply is refunded without VAT is why credit notes copy the categories of the credited invoice.
- **A source that was hard to get.** The ministry's page with the letter on small businesses answered with an error. The agent read a copy hosted elsewhere and wrote down where, with its hash.
- **Something was refused on purpose.** Reverse charge with a foreign customer exists in the law, but the platform cannot tell it from another case with other rules. The ADR says so instead of leaving it open.
- **Test-first, with an exception.** The tests for small businesses failed before the code existed. Those for reverse charge were written before the code but never run against its absence, so only the mutation check shows that they work.
- **Mutation check.** 72 faults, 8 of them database checks removed one at a time. Two were only caught after a test was added.
- **A result that proved nothing.** The first round "caught" every fault, because one test deletes a rate that all runs share, and three runs at the same time broke each other. The round was thrown away.
- **Interrupted twice** by a full context and by a usage limit. The work continued from the commits and a summary.
- **Review.** By the same agent, on its own diff. No second pair of eyes yet.

### 2026-12-26: Slice 7, payments, number series, and API keys (ADR 0025)

Built by an agent in its own worktree with a written brief, while two others worked on tax categories and the demo. The brief listed the questions to decide, such as overpayments and the last active key; the agent answered them, wrote 17 acceptance criteria first, and made the decisions Hamza had delegated.

- **A question from the brief led to a dead end in the design.** "What happens with two formats that could give the same number?" The unique index seemed to answer it. Following a failed issue step by step showed that the series would be blocked for good, so the check moved to the moment a series is created.
- **A new operation showed a flaw in old code.** Revoking a key would have waited for the running requests of that key, because every write locked the key's row from the start. The agent changed when the use of a key is recorded, and amended the two ADRs that had decided it.
- **An event that nobody sent.** The brief asked about invoices with nothing left to pay. They already read as paid, without an `invoice.paid` event.
- **Tests first.** The tests of all three parts were written before the handlers. The hook that forces a race made it possible to test each lock without luck.
- **Mutation check.** 52 mutations. Two showed rules without a test. Four did not compile at first and were rewritten and run again, not counted as caught.
- **Results that proved nothing.** A lint run that was cut off by a time limit printed no findings, which looked like success. A test that had been made stricter failed on the unchanged code too, so the fault it "caught" did not count; the full suite showed that. Both were repeated.
- **Interrupted once** by a usage limit. The work continued from the uncommitted files and a summary.
- **Review.** By the same agent, on its own diff. No second pair of eyes yet.

### 2026-12-26: Slice 5, the demo page (ADR 0023)

Built by an agent in its own worktree with a written brief, while others worked on tax categories and payments. The brief named the goal, the limits to work out, and what the owner had rejected before ("generic"). The agent wrote the acceptance criteria and made the decisions Hamza had delegated.

- **The limit without a counter** came from reading the free plan's documentation first. It offers no counter that is safe with several servers. The API's own idempotency keys already do the job.
- **Numbers were measured, not estimated.** 44 runs of the largest kind gave the size of the files and the database rows. The arithmetic also changed the firewall rule: the first one would have let one address make five million requests a month.
- **Looking at screenshots** in three widths and two languages found what no test did: an English sentence on a German credit note, a path cut off on a phone, and a space between Japanese sentences.
- **Tests that found real defects.** The keyboard test found a button that lost the focus. The test without motion found a line that still moved. The test for "one yen" found that the first prices differed by two.
- **The agent's own additions fitted in late.** It had given the bound on webhook endpoints an error code and a lock of its own. The payments slice, merged in the meantime, had a general one for each. The agent replaced its own.
- **Mutation check.** 52 faults. Two passed at first and led to a test. For the page itself, nine faults were built in at once, each aimed at a different test. All nine tests failed, and the other three passed.
- **Results that proved nothing.** One "12 passed" was the log of the run before. One run failed because ten browsers left no computing time for the PDF renderer. Three groups of Go tests, started side by side, took each other's queue messages. All were repeated.
- **Interrupted** by a usage limit and by full contexts. The work continued from the commits and a summary.
- **Not checked:** production. The setup script ran only against the local API.

### 2026-12-26: Slice 8, first part: erasure and export (ADR 0026)

Built by an agent in its own worktree with a written brief, while another one built the demo. The brief asked for an inventory of personal data, a contract for erasure and export, and three leftovers; the agent wrote 14 acceptance criteria and made the decisions Hamza had delegated.

- **A source corrected our own notes.** They said that the duty to keep invoices overrides the right to erasure. The article names EU and member state law only, so this holds for a German tenant and not for a Japanese one with a customer in the EU. Three documents were changed.
- **A job was not built.** "Delete after the retention period" sounds like a nightly job. Both countries have cases in which the period is longer, and the platform cannot see them.
- **A leftover was refused.** Reversing a payment would break "`invoice.paid` is sent exactly once". The ADR says why instead of building half of it.
- **A fix found a second case.** The brief named the NUL character in texts. A query parameter that is not UTF-8 gave the same `500`.
- **Mutation check.** 43 mutations. One showed a missing case: the credit note of a void could have counted as an open claim.
- **Results that proved nothing.** Fifteen mutations "failed" only because a new test file did not compile yet, and two runs at the same time deleted each other's databases. All of them ran again, from a copy of the commit and with separate names.
- **Not strictly test-first.** The tests of erasure and export were written together with the handlers. Those for the NUL character failed first.
- **Review.** By the same agent, on its own diff. No second pair of eyes yet.

### 2026-12-27: Slice 8, second part: operations (ADR 0027)

By the same agent, right after the first part, on a branch of its own. The brief asked for a threat model, a load test, an alert for the free quotas, and a runbook.

- **The threat model found an error in an earlier decision.** ADR 0023 says that one address needs 17 days to use up the month's calls. The brief repeated the number. Checking it against the code showed that a request to the demo causes up to nine calls to the API, which count too. The real number was 1.7 days.
- **The runbook was tried, not only written.** The restore ran on two local databases, with a comparison of every table and every file. Its SQL ran as well. What needs production is marked as not checked.
- **A load test that was too kind.** The first numbers had no network between the API and the database. The agent added the time that ADR 0003 had measured, and the result was three to six times lower.
- **The name of a test is no proof.** The first draft of the threat model gave `TestEscape` as the proof for text in the XML. That test exists and is about something else. The agent then read the tests that it had not read before.
- **Mutation check.** 48 mutations. Four did not compile at first and were rewritten. Eight passed at first: seven showed weak tests, and one showed a condition that did nothing, which was removed.
- **Left to the owner.** The token for Vercel's quota can also deploy, because Vercel has no smaller one. The workflow works without it and says so.
- **Not strictly test-first.** The tests for the new command failed first. Those of the status check were written together with the code.
- **Review.** By the same agent, on its own diff. No second pair of eyes yet.

### 2026-12-27: Checks in production after the last merge

By the agent that coordinated the slices, not by the ones that built them.

- **Production, slice by slice.** After each merge, a script used the live API as a client would, and KoSIT and Mustang checked files that production had made. This covers what the entries above list as not checked: the demo's setup, the webhooks, and the status check.
- **One failure in eight runs of the demo.** The four live runs passed on the first day. On the second day, one of four never left the start page. A second try would have passed, and the finding would have been lost. The logs showed that the server had answered. The page had no time limit for an answer that never arrives (ADR 0023, D14).
- **The cause is not proven.** About 230 more tries did not repeat it. The fix covers the effect, and two tests that lose an answer on purpose failed before it.
- **A new test that could have failed on some days.** It shared a visitor with another test, and the runs a visitor gets depend on the date. It has a visitor of its own now.
