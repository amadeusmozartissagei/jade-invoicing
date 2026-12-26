# 0023. One guided demo page that calls the live API and is limited by idempotency keys

- **Status:** Accepted. [ADR 0027](0027-operations.md), O5, corrects the arithmetic of D5 (1.7 days, not 17) and halves its limit.
- **Date:** 2026-12-26
- **Decided by:** The AI coding agent, under the roadmap Hamza Pratama delegated on 2026-12-26; for his later review.

## Context

Slice 5 of the [roadmap](../roadmap.md): a stranger opens one page, without signing up, and sees a German and a Japanese invoice go from draft to archived files and a signed webhook. What shapes the design:

- **Issued documents are kept for good.** The database refuses to delete them (ADR 0007). Everything a visitor issues stays.
- **Free plans.** Supabase Free has 1 GB of file storage and a 500 MB database (ADR 0001). Vercel Hobby has 1,000,000 function invocations a month ([Hobby plan][hobby]). Over a limit, a feature stops for up to 30 days.
- **Anybody can call it,** with any tool, as often as they like.
- **What Vercel Hobby offers for limits** (documentation read on 2026-12-26):
  - One firewall rule for rate limiting per project, with a fixed window of at most 10 minutes, counted by address ([rate limiting][waf]). It cannot count per day, and not per successful run.
  - The Runtime Cache is regional and may drop entries at any time ([Runtime Cache][cache]). It has no atomic counter.
- **Webhooks go to public addresses only** (ADR 0022), so a test on one machine cannot receive one from the production code.

## Decisions

### D1. One page in `apps/demo`, not a dashboard

ADR 0004 planned `apps/dashboard`. The roadmap dropped the dashboard: more pages would show only tables. The second Vercel project is now `apps/demo`, a Next.js app with one start page per language (`/`, `/ja`) and one page per run (`/run/<id>`). The rest of ADR 0004 stands.

The browser talks only to the demo's own server, which holds the two API keys. So the API needs no CORS, and no key reaches a browser.

### D2. Four fixed invoices, real requests

A visitor chooses one of four invoices and nothing else. No text from a visitor reaches the API.

| Invoice | What it shows |
|---|---|
| Germany, 19% and 7% | Two rates on one invoice, ZUGFeRD PDF, XRechnung. Books have the reduced rate: § 12 Abs. 2 Nr. 1 UStG with [Anlage 2 Nr. 49][anlage2] |
| Germany, voided | An issued invoice is never deleted; a credit note takes it back |
| Japan, rounding | Tax once per rate gives ¥1,564, tax per line would give ¥1,563 |
| Japan, return | A return invoice (適格返還請求書) that names the original |

The prices of the Japanese food are chosen so that the two ways to round differ by exactly one yen for every rounding a seller can choose, at 8% and at the 1% that applies from April 2027. A test holds that.

The page shows each request and response as they were, with method, path, status, time, and JSON. It leaves out two things and says so: the API key, and the signed download URLs, because whoever has one can read the file.

**Reverse charge** (ADR 0024) is not among the four. It needs more explanation than a visitor reads in a minute.

### D3. The day's limit is a fixed set of idempotency keys

A country has **12 runs a day**, and a visitor **4** of them. Nothing is counted. The day has twelve slots, and each slot is the name of one idempotency key: `demo-2026-12-26-00` to `-11`. Starting a run means creating the draft with a free slot's key:

- `201`: the slot was free, and now it is used.
- a replayed response, `422 idempotency_key_reused`, or `409 idempotency_key_in_use`: somebody has it. Try the next.

The API stores the key in the same transaction as the draft (ADR 0014). So a slot gives one draft, with any number of server instances, after a cold start, and when many requests come at once. It needs no table, no migration, and no new code in the API.

A hash of the day and the visitor's address picks 4 of the 12 slots. The address is not stored, and neither is the hash. An IPv6 customer gets a whole /64 network, so that is one visitor. Vercel sets `x-real-ip` itself and overwrites what a client sends ([request headers][headers]).

The price of this trick: a new visitor can find all of their four slots taken although others are free. When half of the day is used, the chance is 3% (15 of 495 combinations).

**When there is no free slot,** the visitor sees the newest finished run of the same invoice, read-only and labelled as such.

**Rejected:**

- **Counting in the Runtime Cache or in memory.** Two requests at the same time read the same number, and a dropped entry resets the limit.
- **A counter table in our database,** through a new operation of the API. It would work, but it puts the demo's concerns into the product.
- **Only the firewall rule.** It cannot limit what is kept for good.
- **Deleting old demo documents.** The product's promise is that this is impossible.

### D4. The arithmetic

Measured with the real renderer on 2026-12-26:

| Run | Files | Size |
|---|---|---|
| Germany, two rates | PDF 44.8 kB, XML 7.1 kB | 51.9 kB |
| Germany, voided | two PDFs, two XML files | 97.5 kB |
| Japan, rounding | PDF | 49.9 kB |
| Japan, return | two PDFs | 86.2 kB |

- **Storage.** The worst day is 12 runs of the largest kind in each country: 12 × (97.5 + 86.2) kB = 2.2 MB. 1 GB lasts about **450 days**.
- **Database.** 44 runs with a void grew it by 1,155,072 bytes, so 26 kB for each. 24 runs a day make 0.63 MB, at most **230 MB a year** of 500 MB. About a quarter of that is idempotency keys, which are deleted after a day.

This is at full use every day. If that ever happens, the demo has done its job, and the numbers in `lib/limits-public.ts` can go down.

### D5. One firewall rule against load

400 requests in 10 minutes for each address, static files not counted. The longest run needs about 20 requests. The rule answers before any function runs.

The longest window was chosen on purpose. A limit of 120 a minute sounds similar, but lets one address make 5 million requests a month. With this rule it is 1.7 million. That is still more than Hobby includes, so one determined address could use up the month in 17 days (see Consequences).

### D6. The state of a run comes from the API

A run is an invoice: `de-<invoice ID>`. The page is rebuilt from the API every time, so a reload, a shared link, and a second visitor in the middle of a run all work, and the server keeps nothing.

- **Only runs are visible.** The buyer of an invoice must be the buyer of one of the four scenarios. Any other document of the tenant is a `404`.
- **The API decides the order.** Issuing twice or voiding a draft is refused by its rules, not by ours.
- **What the API does not keep** goes into the Runtime Cache for 30 days: the webhook as it arrived, and the original answers. Each has a fallback. When it is gone, the page shows what the API says now, and says that the first answer is no longer kept.

### D7. The receiver answers 2xx only when the signature and the time are right

It uses the official `standardwebhooks` library, which also refuses a timestamp more than 5 minutes off. Everything else gets `401`, and the API tries again. A repeated delivery keeps the time of the first arrival.

### D8. The API's files go through the demo's server

The signed URL never leaves the server. Vercel's CDN keeps a file for 30 days, because it never changes. The browser computes the SHA-256 of the PDF it shows and compares it with the API's. Only when they match does the page say so.

### D9. A strict Content Security Policy, at the price of static pages

Each page gets a fresh nonce, `default-src 'none'`, and no inline script or style without it. Next.js can add the nonce only when it renders the page for the request. So the start page is not a static file, and the first byte comes from a function in Frankfurt.

### D10. A tenant has at most 5 webhook endpoints

ADR 0022 left this open. Every event goes to every enabled endpoint, and none is ever deleted, so one tenant could send any number of requests to one victim. Creating the sixth answers `409 limit_reached`. Disabled endpoints count, because one can be switched on again; an unused one gets a new URL with `PATCH`.

### D11. The reason of a void is in the language of the document

The credit note of a void had the note `Voids invoice 4: <reason>`, which the PDF prints. On a German or Japanese document it was the only English sentence. It is now `Storno der Rechnung 4: …` and `請求書番号4の取消し：…`. This amends ADR 0016, I5.

### D12. The end-to-end test runs the real API with another transport

`apps/api/internal/demoserver` is a separate command with the same HTTP handler and the same drain. It keeps files in memory and sends webhooks to the demo on the same machine. Production code has no switch for that, because a switch can be set by mistake. Vercel builds only `cmd/api`.

### D13. The look comes from the subject

The project's icon is 玉 (jade), which is written in five strokes, and an invoice here has five steps. So each step writes one stroke. The page is a ledger: ruled paper, double red lines, a seal for Japan, and a dated office stamp for Germany. Motion runs only for visitors who did not ask for less.

### D14. The page waits 15 seconds for an answer, then says so

*Added on 2026-12-27, decided by the agent.* A check of the live page found a button that said "Creating the draft…" for 20 seconds and would never have stopped. The server had answered `201`; the browser never asked for the next page. About 230 more tries, live and local, did not repeat it, so the cause is not proven. The most likely one is an answer that got lost on the network.

What is certain is that the page had no limit for that case. For a browser, an answer that never comes is not an error, and the Next.js router waits for ever too. Now every request of the page goes through `lib/ask.ts`, which gives up after 15 seconds. A page change that takes as long becomes a normal page load. The server gives up on a request to the API after 12 seconds, so its own message normally comes first. Trying again is safe: a step cannot happen twice (D6), and a second start only uses one more of the visitor's runs.

### Dependencies

Exact versions, with a lockfile. `npm audit` reported nothing on 2026-12-26.

| Package | License | Why |
|---|---|---|
| `next` 16.5.3, `react`, `react-dom` 19.3.1 | MIT | The app |
| `@vercel/functions` 4.0.8 | Apache-2.0 | Runtime Cache |
| `standardwebhooks` 1.4.2 | MIT | Signature check |
| `pdfjs-dist` 6.5.438 | Apache-2.0 | Shows the PDF; phones cannot do it in a frame. Loaded only when needed |
| `server-only` 0.0.1 | MIT | The build fails if a file with keys reaches the browser |
| `typescript` 5.9.3 | Apache-2.0 | Build |
| `openapi-typescript` 7.13.0 | MIT | Types from the contract, checked in CI |
| `eslint` 9.39.5, `eslint-config-next` 16.5.3 | MIT | Lint |
| `@playwright/test` 1.66.1 | Apache-2.0 | End-to-end tests |
| `@axe-core/playwright` 4.14.1 | MPL-2.0 | Accessibility check, tests only |
| `subset-font` 2.10.0 | BSD-3-Clause | Cuts the fonts |

Fonts: Zen Kaku Gothic New and M PLUS 1 Code, both SIL OFL 1.1, from a fixed commit of `google/fonts` with checked hashes. They have Latin and Japanese in one design. Cut down to the 575 characters in use they are 165 kB instead of several megabytes. A test fails when a text needs a character that is not there.

No CSS framework, component library, or translation library: there is one page and two languages.

## Acceptance criteria

1. A German invoice goes from draft to ZUGFeRD PDF, XRechnung, and checked webhook on the page. A Japanese one goes to a return invoice.
2. Each step shows the real request and response. Neither an API key, nor a signing secret, nor a signed URL reaches the browser or the log.
3. The PDF is drawn on the page. A changed file is not called unchanged.
4. A slot gives one run, also when many requests come at once. A visitor gets 4 a day in each country, and all visitors together 12.
5. A visitor without a free slot sees the newest finished run, labelled and without a button to issue.
6. The state survives a reload, a shared link, and a change of language.
7. Pending files, a failed file, a lost connection, an API that does not answer, and an unknown address each have their own words.
8. A hostile visitor cannot reach other documents, run steps out of order or that do not belong to the invoice, start runs from another site, or send an event of their own.
9. The Content Security Policy stops an injected script, and the page works without errors in the console.
10. No axe violations in any main state, in both languages. The whole run works with the keyboard only, on a phone width, and without motion when the visitor asked for that.
11. Types come from the contract, and CI fails when they differ. The end-to-end test runs against the real Go API.
12. A tenant has at most 5 webhook endpoints, also when several are created at once. Another tenant is not affected.
13. The note of a void is in the language of the document.

## Consequences

**Positive**

- The demo needs no table, no migration, and no exception in the API. It is a client like any other, and its limit is a feature of the product.
- Every claim on the page links to the ADR or the source behind it.

**Negative, and how we handle it**

- **Three addresses can use up a country's day.** Later visitors still see the whole story from a finished run.
- **One address can use up the month's function calls** in about 17 days of constant requests, and then the demo and the API stop, because Hobby counts them together. The API is public too, so this risk is not new. If it happens: block the address in the firewall.
- **Anybody with the link of a run can issue or void it.** That is the point of a link that can be shared, and the documents are invented.
- **A run in production takes 3 to 15 seconds** for its files (ADR 0017). The page says so.
- **An API that does not answer gives a page with status `200`,** because Next.js cannot set another status there. Search engines do not index runs.

**How it was checked**

- **Unit tests** (`apps/demo/lib`, 36) cover the slots, the visitor, the state of a run, the signature, the tax comparison, and the food rate. **End-to-end tests** (`apps/demo/e2e`, 12) cover the criteria on the built page.
- **Mutation check.** 52 mutations: 40 in the unit-tested rules, 9 on the page, and 3 for D10. All fail a test now. Two passed at first, rounding half up and a failed file that counted as a step, and got a test.
- **By hand:** the page with the API switched off, and with an empty cache. The setup script ran twice against the local API with a stand-in for the Vercel CLI.
- **Not checked:** production. The script and the firewall rule have never run against the real services.

## Follow-ups

- **After the first deployment:** one run of each invoice, so that there is a finished run to show when the limit is reached.
- **An alert before a quota is reached** is part of slice 8.
- **On 1 April 2027** the food on the Japanese invoices switches to 1% by itself. Look at the page that day.

[hobby]: https://vercel.com/docs/plans/hobby
[waf]: https://vercel.com/docs/vercel-firewall/vercel-waf/rate-limiting
[cache]: https://vercel.com/docs/runtime-cache
[headers]: https://vercel.com/docs/headers/request-headers
[anlage2]: https://www.gesetze-im-internet.de/ustg_1980/anlage_2.html
