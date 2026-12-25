# Project evaluation and market needs

- **Date:** 2026-12-26
- **Method:** every document in `docs/` was compared with the code, the live API, and the production database. Market needs come from a web search on the same day. Vendor blogs are marked as such; legal claims link to the domain notes, which hold the primary sources.

## What the project is

An API that a client company calls to issue legally compliant invoices to its own customers, in Germany or Japan. The API owns the parts that are easy to get wrong: tax rounding, gapless numbering, immutability after issue, corrections, and the archived file.

## Where it stands

| Area | State | Evidence |
|---|---|---|
| Tenants, API keys, seller profile, customers | Done | `routes.go`, tests |
| Drafts, tax engine, issue, void, correct | Done | ADR 0015, ADR 0016 |
| PDF rendering and storage | Code done. The migration was pushed on 2026-12-26; the Storage key, Vercel variables, and Vault secrets are not set, so production renders nothing yet | ADR 0017 |
| Webhooks | Events and deliveries are written; nothing sends them, and there is no endpoint to register a receiver | `issue.go`, `routes.go` |
| Payments, API key management, number series | In the contract and the schema only | `openapi.yaml` |
| XRechnung, ZUGFeRD | Nothing yet | |
| Dashboard, GDPR, operations | Nothing yet | |
| README | Missing on the day of the evaluation | |

15 of the contract's 29 operations are routed. Phase 0 is complete and phase 1 is about two thirds complete, built on roughly eight working days in November.

## Is the code good?

Yes, with specific gaps.

**Strong**

- Invariants live in the database as well as in Go: immutability triggers, forced row-level security, gapless counters.
- The tax engine is pure, uses exact decimals, and is compared with an independent implementation.
- Issue, number, event, and queue message commit in one transaction.
- `golangci-lint` and `go vet` are clean, and CI passes, including `-race` and veraPDF.

**Gaps**

1. **Go 1.27.3 has five reachable standard-library vulnerabilities**, fixed in 1.27.5 (`govulncheck`). CI does not scan for them.
2. **The deployed code was ahead of the database for a month.** Issuing sends to the `render_pdf` queue, which did not exist in production until 2026-12-26. Nothing checks the deployed schema against the code.
3. **83 of 140 tests need Docker** to run locally. The owner does not want Docker on his machine.
4. **Only standard-rated VAT is supported.** Reverse charge and small-business invoices cannot be issued.
5. **No README**, so a reviewer who opens the repository has no entry point.

## What the market needs

| Need | Evidence | Do we have it? |
|---|---|---|
| For domestic B2B supplies, German issuers whose prior-year turnover was above €800,000 must send structured e-invoices from **1 January 2027**, the others from 2028. Small amounts, tickets, small businesses, and some tax-exempt supplies stay outside the duty | § 27 Abs. 38 UStG, [germany-e-invoicing.md](../domain/germany-e-invoicing.md#transition-timeline) | **No.** We issue plain PDFs, which stop qualifying |
| API-first sellers lack exactly this: Stripe "doesn't generate or transmit legally compliant e-invoice files on its own" | [Stripe docs](https://docs.stripe.com/invoicing/e-invoicing) | No |
| ZUGFeRD as the default (one file for people and machines), XRechnung when the buyer asks | [Wavect](https://wavect.io/blog/stripe-billing-e-invoicing-2027/) (consultancy) | No |
| Around the XML: tax category mapping, buyer master data, an unalterable archive, and a correction lifecycle. "Budget for those four systems, not for the XML" | Wavect | Archive, corrections, and master data yes; tax categories no |
| Store the validation result with the validator and rule-set version; refuse to send a file that fails | Wavect; [BMF-2025 Rn. 35a](../domain/germany-e-invoicing.md#errors-corrections-and-recurring-invoices) recommends keeping the report | No |
| Reverse charge and small-business (Kleinunternehmer) invoices | [Rechnungskit](https://rechnungskit.de/en/guides/stripe-invoices) (vendor); open-source requests such as [gewerber-backend #50](https://github.com/Gewerber/gewerber-backend/issues/50) | No |
| Correct output, not only output: Invoice Ninja rounded quantities in its XML, so quantity times price no longer matched the line | [invoiceninja #13539](https://github.com/invoiceninja/invoiceninja/issues/13539) | Our stored amounts and one tax engine are the right base |
| Webhooks with signatures, retries, logs, and replay | Vendor guides from Hookdeck and Shopify | Designed, not built |
| Japan: missing registration number, no per-rate split, per-line rounding are the common errors | Accountants' blogs, e.g. [ayusawa-partners.jp](https://ayusawa-partners.jp/column/invoice-zeimu-chousa) | **Yes**, all three are prevented |
| Japan: Peppol JP PINT | Voluntary; no reliable adoption figure for small firms was found | Not needed now |

Companies hiring juniors for Japan look at the GitHub profile first: readable code, commit history, pull requests, and README quality ([Japan Dev](https://japan-dev.com/blog/building-a-tech-portfolio-for-japanese-employers)). Junior roles that accept overseas candidates are rare, so evidence counts ([TokyoDev](https://www.tokyodev.com/articles/job-hunting-as-a-junior-developer-in-japan)).

## What the review added

GPT Astra 6.3 and Gemini Helium read the same documents and code on 2026-12-26. Confirmed in the code afterwards:

- Messages the drain read but never started count as attempts (`worker.go`).
- `GET` of an invoice can mix two versions under a concurrent `PATCH` (`READ COMMITTED`, several queries).
- The credit note of a voided Japanese invoice shows the original supply date as the return date (`issue.go`, `view.go`).
- The PDF sets the wrong total in bold when there is a prepaid amount (`invoice.typ`).
- EN 16931 rule BR-CO-26 needs a seller identifier, registration number, or VAT ID. A seller with only a tax number would fail it.
- An idempotency record stores the response as sent, so it would store a webhook secret.

Not a defect: an invoice with nothing left to pay is reported as `paid`.

## Can it be finished?

Yes. The remaining risk is concentrated in one place: producing a ZUGFeRD PDF, because Typst cannot write the XMP block the format needs (ADR 0006). Everything else is known work on foundations that already exist. The roadmap as written is too wide, though: phases 4 and 5 list features no user asked for, while the feature with a legal deadline waits in phase 2.
