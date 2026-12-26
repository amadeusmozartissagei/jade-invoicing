# Demo

The public page of jade-invoicing. A visitor chooses one of four fixed invoices and follows it from draft to archived files and a signed webhook, through real requests to the live API. The decisions are in [ADR 0023](../../docs/adr/0023-public-demo.md).

Next.js (App Router) and TypeScript. Needs Node.js 24, Go, and the PostgreSQL 17 binaries. No Docker.

```bash
bash ../../scripts/local-db.sh start               # the database of the API tests
(cd ../api && sh scripts/fetch-typst.sh)           # once: the PDF renderer
npm ci
export TEST_DATABASE_URL=postgresql://postgres:postgres@127.0.0.1:44322/postgres
bash scripts/local.sh dev                          # http://127.0.0.1:3100, with the real API on port 3101
```

| Command | What it does |
|---|---|
| `npm run lint`, `npm run typecheck`, `npm test` | ESLint, TypeScript, unit tests |
| `npm run build && npm run e2e` | Playwright against the real API; needs `TEST_DATABASE_URL` and `npx playwright install chromium` |
| `npm run types:api` | Generates `lib/openapi.gen.ts` from the contract; CI fails when it differs |
| `npm run fonts` | Cuts the fonts down to the characters in use; needed after a text changes |
| `npm run social-image` | Draws the images for shared links |

Where to find things: the four invoices are in `lib/scenarios.ts`, the limits in `lib/limits.ts`, the state of a run in `lib/runs.ts`, and all words in `lib/text`.
