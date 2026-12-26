# jade-invoicing

An API that issues invoices which follow Japanese and German law. The name is **JA**pan + **DE**utschland.

[![CI](https://github.com/amadeusmozartissagei/jade-invoicing/actions/workflows/ci.yml/badge.svg)](https://github.com/amadeusmozartissagei/jade-invoicing/actions/workflows/ci.yml)

**[Try the live demo][demo].** Choose one of four invoices and follow it from draft to PDF, XML, and signed webhook. No account needed.

[![The demo after a run: the PDF of a German credit note, and a journal with each API request](docs/images/demo.png)][demo]

A company calls the API to manage its customers and issue invoices to them. The API owns the parts that are easy to get wrong:

- **Tax.** German VAT and Japanese consumption tax, exact decimals, rounded once per rate and invoice.
- **Numbers.** Gapless per number series, also when many invoices are issued at once.
- **Immutability.** An issued invoice cannot change. Corrections are new documents that point to the original.
- **Files.** Every issued document becomes an archival PDF/A-3b. German ones also become an XRechnung.

## 日本語の概要

jade-invoicing は、日本とドイツの税制に沿って請求書を発行する API です。日本の適格請求書と、ドイツの電子請求書（XRechnung、ZUGFeRD）に対応しています。

- **デモで確認できること：** 4件の請求書から1つを選び、下書きの作成から、発行、PDF・XML の保存、署名付き Webhook の受信までを、稼働中の API で順に確認できます。登録は不要です。[デモ][demo]の右上にある「日本語」から、日本語のページに切り替えられます。
- **重視した点：** 税率ごとに1回の端数処理、欠番のない請求書番号、発行後の変更を拒否するデータベース、利用企業ごとのデータの分離です。税務上のルールには、国税庁などの一次資料を出典として示しています。
- **作り方：** Go、PostgreSQL（Supabase）、TypeScript（Next.js）を使い、すべて無料プランで動かしています。コードは、Hamza Pratama の指示のもとで AI コーディングエージェントが書きました。判断の経緯と確認の方法は、[記録（英語）](docs/ai-workflow.md)にまとめています。

会社名・人名・番号はすべて架空のものです。法律や税務の助言ではありません。

## Status

Every slice of the [roadmap](docs/roadmap.md) is built and deployed.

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
| Operations | Works. An alert comes before the database or the file storage is full, and when the worker stops. Vercel's own quotas are watched only when the owner adds a token for them. There is a [threat model](docs/security/threat-model.md), a [load test](docs/operations/load-test.md), and a [runbook](docs/operations/runbook.md). There are no backups: the free plan has none, and all data is invented |
| Live demo | Works. One guided page in English and Japanese, on the public API. Limited to 12 runs a day for each country, because issued invoices stay for years |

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
- The demo counts its daily runs without a counter: each run uses up one of the day's idempotency keys ([ADR 0023](docs/adr/0023-public-demo.md)).
- One number series can issue about 20 invoices a second, because numbers without gaps are given out one after the other. That was measured, and it is far more than the free plan allows ([load test](docs/operations/load-test.md)).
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

More commands are in [`apps/api/README.md`](apps/api/README.md). The demo page has [its own](apps/demo/README.md); it runs against the real API on one machine.

## Built with an AI coding agent

Hamza Pratama decides and reviews; an AI coding agent writes most of the code. [`docs/ai-workflow.md`](docs/ai-workflow.md) records who decided what, what went wrong, and how it was checked.

## License

[MIT](LICENSE). All data in this repository is synthetic. This is a portfolio project, not legal or tax advice.

[demo]: https://jade-invoicing.vercel.app
