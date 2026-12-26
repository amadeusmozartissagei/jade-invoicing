# Roadmap

**Status: second version, 2026-12-26,** after a review by two other models (GPT Astra 6.3 and Gemini Helium). It replaces the phase list that used to be in `CLAUDE.md`. Hamza asked for the review and left the decisions to the agent. Both reviewers agreed to this version. Based on [the evaluation](research/2026-12-26-project-evaluation.md).

**All slices below are merged and deployed since 2026-12-27.** New work needs a new slice here first.

## Goal

A stranger opens the README, tries the live demo without signing up, and sees a German invoice go from draft to a validated ZUGFeRD file and a signed webhook, and a Japanese one to a qualified invoice.

## Order of work

Each slice is one or more pull requests, merged only when CI is green.

### 0. Baseline

- Tests run locally without Docker: native Postgres, stand-ins for what only Supabase has, an in-memory file store. CI keeps the real Supabase stack and decides whether a change ships.
- Go 1.27.5, current `golang.org/x/net`, `govulncheck` in CI.
- `/readyz` fails when production lacks a migration the code needs.
- README: what it is, how to run it, architecture, what works today.
- Production renders PDFs (Storage key, Vercel variables, Vault secrets). *The Storage key needs the owner.*

### 1. Correctness and recovery

Defects found by the review and confirmed in the code:

- The drain reads five messages at a time and counts a read as an attempt, so messages it never started can be given up. Read one at a time.
- `GET` of an invoice reads the header and the lines in separate snapshots, so a concurrent `PATCH` can give old totals with new lines. Read in one snapshot.
- Voiding a Japanese invoice prints the original supply date as the return date.
- The PDF sets the wrong total in bold when there is a prepaid amount.
- A file that failed for good is visible only in the logs. Record the state per file, show it in `GET /files`, and let an operator queue it again.

### 2. XRechnung

- Our own CII writer in Go, `encoding/xml` over the issued snapshot. It never calculates: it prints the stored amounts.
- Document types 380, 381, and 384 (XRechnung 3.0).
- What XRechnung needs beyond § 14 UStG (seller contact, IBAN, buyer reference, electronic addresses) is checked before the number is taken. A seller with only a tax number gets a BT-29 identifier (BR-CO-26).
- KoSIT validator in CI, pinned, with files that must fail as well as files that must pass.

### 3. ZUGFeRD

- Spike first: Typst attaches `factur-x.xml`; Go appends an incremental update with the XMP block. If the three validators do not accept it, this decision is reopened before anything is built on it.
- EN 16931 profile. PDF and XML of one document show the same values, checked by a test that extracts the XML.
- veraPDF, Mustang, and KoSIT in CI.
- A validation record per file: ruleset versions and the file's hash. CI proves the generator; the record says exactly that and does not claim that each live file went through KoSIT.

### 4. Webhooks

- Endpoints, encrypted secrets, rotation, delivery with retries, protection against private addresses, delivery log, redelivery (ADR 0009; `docs/design/api.md` criteria 7, 8, 10).
- Before the first response that contains a secret: idempotency records must not store it.
- Signatures checked against the Standard Webhooks reference library.

### 5. Demo

- One guided bilingual page (Next.js, TypeScript): draft, issue, download PDF and XML, watch the webhook arrive.
- Synthetic data only. Anonymous visitors choose from fixed scenarios. Limits on requests, documents, and storage.
- Japanese summary in the README.

**He can apply for jobs from here.**

### 6. Domestic tax categories

- Japan's food rate: 1% instead of 8% from 1 April 2027 to 31 March 2029 ([source](domain/japan-qualified-invoice.md)). First in this slice, because it has a date. The rate table, the reduced-rate mark, and invoices that mix 8% and 1% are affected. Found during slice 1.
- Reverse charge (AE), then small business (E, § 19 UStG), each with its primary source, the mandatory note on the PDF, and invalid examples.

### 7. Rest of the contract

- Payments with `invoice.paid`, number series, API key operations. After this, every operation in `openapi.yaml` exists.

### 8. GDPR and operations

- Customer erasure that keeps what the law retains, data subject export.
- Threat model, a short load test, an alert before a free-tier quota is reached.

## Not planned

| What | Why |
|---|---|
| Intra-community and export categories (K, G) | Outside the domestic e-invoicing duty |
| Multi-page dashboard | One page shows the core flow; more pages show only tables |
| Field-level encryption of all personal data | No user asked for it; webhook secrets are encrypted |
| Tenant quotas, admin export, audit search | No user asked for them |
| Terraform for every environment, tracing backend | Two hosted projects; structured logs are enough |
| XRechnung 4.0 | Not final before spring 2027; 3.0 stays valid until at least July 2027 |
| Peppol, JP PINT, DATEV, receiving invoices | Separate products |

## What the review changed

| Question | Decision | Why |
|---|---|---|
| Own CII writer or GOBL | Own writer. Both agreed | The database holds the legal amounts; a second model is a second place for them to differ |
| XMP in a Typst PDF | Incremental update in Go, after a spike. Both agreed | No second runtime on Vercel |
| Tax categories or webhooks first | Webhooks. Both disagreed with the draft | Events are already written and nothing sends them; it completes the demo |
| Dashboard or demo page | Demo page. Both agreed | Same evidence of TypeScript, far less code |
| README | Moved from slice 5 to slice 0 (Astra) | Reviewers read it first |
| K and G | Dropped (both) | Cross-border |
