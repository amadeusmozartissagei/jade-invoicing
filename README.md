# jade-invoicing

An API that issues invoices which follow Japanese and German law. The name is **JA**pan + **DE**utschland.

[![CI](https://github.com/amadeusmozartissagei/jade-invoicing/actions/workflows/ci.yml/badge.svg)](https://github.com/amadeusmozartissagei/jade-invoicing/actions/workflows/ci.yml)

A company calls the API to manage its customers and issue invoices to them. The API owns the parts that are easy to get wrong:

- **Tax.** German VAT and Japanese consumption tax, exact decimals, rounded once per rate and invoice.
- **Numbers.** Gapless per number series, also when many invoices are issued at once.
- **Immutability.** An issued invoice cannot change. Corrections are new documents that point to the original.
- **Files.** Every issued document becomes an archival PDF/A-3b. German ones also become an XRechnung.

## Status

Under construction, in public. The order of work is in the [roadmap](docs/roadmap.md).

| Area | State |
|---|---|
| Customers, drafts, tax calculation, issue, void, correct | Works |
| Special tax cases | Works. Germany: reverse charge between domestic businesses, and small businesses without VAT. Japan: the 1% food rate from April 2027 |
| PDF for Germany and Japan | Works. The API shows whether a file is pending, ready, or failed, and a failed one can be made again |
| XRechnung for Germany | Works. Issuing refuses a domestic B2B invoice that could not become a valid one. CI runs KoSIT's validator on every document type |
| ZUGFeRD for Germany | Works. Every German PDF carries the invoice as XML; CI runs veraPDF, Mustang, and KoSIT |
| Webhooks | Works. Signed events with retries, secret rotation, a delivery log, and redelivery |
| Payments | Works. `invoice.paid` is sent once, when the payments reach the amount due |
| Erasure and export | Works. Erasing a customer keeps only what tax law asks for, and the database refuses to delete an issued document before its retention period is over |
| Number series and API keys | Works. Two series can never give the same number, and a tenant cannot revoke its last key |
| Live demo | Planned |

The [OpenAPI contract](openapi/openapi.yaml) describes 32 operations. All of them work.

## How it works

```mermaid
flowchart LR
  client[Client company] -->|REST, API key| api[Go API on Vercel]
  api -->|one transaction per request, row-level security| db[(Supabase Postgres)]
  api -->|issue: document, number, event, queue message| db
  cron[pg_cron] -->|when the queue has work| drain[Drain endpoint, same Go API]
  drain -->|PDF with Typst, XML| files[(Supabase Storage)]
  drain -->|signed webhook, retries| client
  client -->|signed download URL| files
```

Some decisions worth reading:

- The database enforces the rules too. Triggers refuse changes to issued documents, and row-level security separates tenants even if the Go code forgets to ([ADR 0007](docs/adr/0007-data-model-invariants-in-postgres.md)).
- Issuing is one transaction: totals, number, event, and queue message commit together or not at all ([ADR 0016](docs/adr/0016-issue-void-correct-and-outbox.md)).
- A person can ask for erasure while tax law asks for their invoices. The API removes what no law keeps, marks the rest as restricted, and leaves the end of the retention period to the client ([ADR 0026](docs/adr/0026-erasure-and-export.md)).
- A webhook goes to a URL the client chose. The address is checked at the moment of the connection, so a host name cannot lead into a private network ([ADR 0022](docs/adr/0022-webhook-delivery-worker.md)).
- The tax engine is a pure function, tested against an independent implementation ([ADR 0015](docs/adr/0015-invoice-drafts-and-tax-engine.md)).
- Everything runs on free tiers, which shaped the background jobs ([ADR 0003](docs/adr/0003-background-jobs-on-free-tier.md)).

All decisions are in [`docs/adr`](docs/adr). Every legal rule in the code has a source in [`docs/domain`](docs/domain).

## Run it

Needs Go 1.27.5 and the PostgreSQL 17 binaries. No Docker.

```bash
bash scripts/local-db.sh start   # creates a local database and applies the migrations
cd apps/api
sh scripts/fetch-typst.sh        # the PDF renderer, checked against its SHA-256
export TEST_DATABASE_URL=postgresql://postgres:postgres@127.0.0.1:44322/postgres
go test ./...
```

More commands are in [`apps/api/README.md`](apps/api/README.md).

## Built with an AI coding agent

Hamza Pratama decides and reviews; an AI coding agent writes most of the code. [`docs/ai-workflow.md`](docs/ai-workflow.md) records who decided what, what went wrong, and how it was checked.

## License

[MIT](LICENSE). All data in this repository is synthetic. This is a portfolio project, not legal or tax advice.
