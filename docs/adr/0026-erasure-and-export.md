# 0026. Erase a customer at once, keep its issued documents restricted, and let the tenant end their retention

- **Status:** Accepted
- **Date:** 2026-12-26
- **Decided by:** The AI coding agent, under the roadmap Hamza Pratama delegated on 2026-12-26; for his later review. The legal sources were read by the agent and are in [retention-and-gdpr.md](../domain/retention-and-gdpr.md).

## Context

A person can ask a company to erase their data. Tax law makes the same company keep its invoices for years, and invoices contain that person's name and address. The company is our tenant and, most likely, the controller; this platform processes the data for it and has to help it with such requests (Art. 28(3)(e) GDPR). Until now the API could not erase a customer at all.

This ADR says what the software does. It is not legal advice, and it does not decide whether a request is justified: the tenant does.

### Where personal data is

Every table and bucket, checked on 2026-12-26 against the migrations:

| Place | Data about a customer | When the customer is erased |
|---|---|---|
| `customers` | Name, address, contact person, email, VAT ID, external reference | Emptied. The row stays, with its ID and `erased_at` |
| `invoices` and children, drafts | Buyer reference, note, order reference, line texts | Deleted |
| `invoices` and children, issued | The same, frozen | Kept, restricted |
| `invoice_parties` | The buyer as printed (issued documents only) | Kept, restricted |
| `payments` | `method` and `external_ref`, free text | Kept with the document |
| `invoice_files`, bucket `invoice-files` | The PDF and the XML of issued documents | Kept with the document |
| `idempotency_keys.response_body` | Copies of answers, for 24 hours | Every copy with the customer's ID is deleted |
| `events`, `webhook_deliveries`, `webhook_attempts` | None: IDs, numbers, dates, and amounts (ADR 0009, W2) | Unchanged |
| `pgmq` queues and archives, `invoice_file_jobs` | None: IDs | Unchanged |
| `audit_log` | None: IDs and field names (ADR 0014) | Unchanged, plus one entry |
| Server log | None: paths without the query string, IDs, and errors | Unchanged |
| `seller_profiles`, `api_keys`, `tenants`, `webhook_endpoints` | None. The tenant's own data | Unchanged |
| Backups | None exist (ADR 0027) | |

## Options

**How issued documents of an erased customer are marked.**

- **A. A column on `invoices`.** Issued rows never change (ADR 0007), so this needs an exception to that rule, and a void after the erasure would have to copy the mark.
- **B. Derive it from the customer's `erased_at`.** One value, no exception, and every later document of the customer has it too.

**What an open invoice does to a request for erasure.**

- **A. Refuse until it is paid.** Payments are optional in this API. A tenant that does not record them could never erase anyone.
- **B. Erase, keep the invoice, and say in the answer that it is open.**

**How documents leave after their retention period.**

- **A. A job deletes them when `retention_until` passes.** The date is only the earliest one. In Germany the period does not end while a tax assessment that needs the document is open (§ 147 Abs. 3 AO). In Japan a business year with a loss needs ten years instead of seven. The platform knows neither.
- **B. List them, and let the tenant erase each one with an explicit statement.**

**How an export stays below Vercel's 4.5 MB.**

- **A. A file in Storage, written by a job.** No size limit, but a new kind of file full of personal data, which then needs its own lifetime.
- **B. Pages cut by size.** Nearly every customer fits in one answer.

## Decision

Option B in all four.

**E1. `POST /v1/customers/{id}/erase`.** It empties the customer's row, deletes its drafts and the stored answers that contain its ID, and writes one audit entry, in one transaction. A check constraint makes the database refuse an erased row that still has a value in any of these fields.

**E2. An erased customer no longer exists for the API.** `GET`, `PATCH`, and a new invoice for it answer as for an unknown ID, and lists leave it out. That needs no new error, and no caller can forget a case.

**E3. The answer says what is left.** `deleted_drafts`, `kept_documents`, `kept_until` (the latest date), and `open_documents` (invoices that are not fully paid). Asking again is safe: it answers the current state and changes nothing.

**E4. Issued documents are restricted.** `restricted_at` on a document is the time its customer was erased. `GET /v1/invoices` leaves these out unless `restricted=true` asks for them, and nothing new can refer to them. Reading one by its ID, downloading its files, recording a payment, and voiding it still work: a tax audit, an open claim, and a wrong invoice are what the document is kept for. A partial credit note is not possible any more, because it needs the customer; the tenant voids the invoice instead.

**E5. Every API key may erase.** Keys have no scopes in this product. The audit entry names the key.

**E6. `GET /v1/customers/{id}/export`.** The customer's data and all its documents, each as the API returns it, with its payments and its files (metadata and a link that works for 5 minutes). It works for an erased customer too: then `customer` is `null` and the documents are the ones that are kept. A page ends after 100 documents or about 3 MB, and `next_cursor` continues. The export leaves out what is no data about the person: audit entries, events, and the 24-hour copies of the same answers.

**E7. The end of retention is the tenant's decision.** `GET /v1/invoices?retention_ended=true` lists issued documents whose `retention_until` has passed, of every customer. `POST /v1/invoices/{id}/erase` with `{"no_duty_to_keep": true}` erases one: its files, its payments, and its rows. The field makes the caller state what the platform cannot know. Before the date it answers `409 retention_not_over`.

**E8. The database holds the date, too.** Deleting an issued document, its payments, or its files fails in a trigger until `retention_until` has passed in the tenant's time zone, for every role. So a bug in Go cannot delete a document early.

**E9. A document goes after the ones that refer to it.** A credit note prints the number of its invoice, and an issued document never changes. `409 document_referenced` says so. The list is newest first, so working through it in order succeeds.

**E10. Files go first.** Storage takes no part in a database transaction. The handler deletes the rows, then every object below the document's prefix, and commits last. When something fails, the rows are still there and the same request finishes the work. The prefix also catches a file whose row was never written.

**E11. The event history stays.** It has the number and the amounts, but nothing about a person, and it shows why a number is missing: the audit entry of an erased document has its number, issue date, and end of retention.

### Leftovers of slice 7

- **A NUL character in a text** is now refused with `422 invalid_value` and a pointer. PostgreSQL cannot store it, so it was a `500`. The check is in the request validator, for every operation.
- **`cmd/admin create-key`** makes a key for a tenant that lost its last one. The limit of 20 active keys does not hold for the operator, because the lost keys may be 20.
- **Reversing a payment, and settling an invoice with a credit note, are not built.** Both can turn `paid` back into something else. Then `invoice.paid` is no longer sent exactly once (ADR 0025, P5), and clients need a new event and a rule for refunds. That is a change of the payment model, not a leftover. The limit stays documented: record the right payments, or void the invoice.

## Acceptance criteria

1. Erasing empties every field of the customer that holds data about it, deletes its drafts, and leaves no copy in `idempotency_keys`. A search of all tables for the erased values finds them in issued documents only.
2. An erased customer answers `404` to `GET` and `PATCH`, is in no list, and cannot get a new invoice, credit note, or corrected invoice. Its `external_ref` can be used again.
3. The answer has the numbers of E3. A second request answers `200` with the current state, no second audit entry, and the same `erased_at`.
4. A document of an erased customer is unchanged and has `restricted_at`. It is in no list without `restricted=true`, and in that one no other is. It can be read, paid, and voided; the credit note of the void is restricted as well.
5. The audit entry has the key, the customer's ID, and counts, and none of the erased values.
6. Another tenant's customer answers `404` and does not change.
7. A draft that is created or issued while its customer is erased never leaves a draft behind, and never a `500`.
8. The export has the customer, and every document with its lines, parties, payments, and files. It works after an erasure. Pages stay below 4.5 MB and together have every document once.
9. `retention_ended=true` lists exactly the issued documents whose date has passed.
10. Erasing a document needs the date to have passed and the statement `no_duty_to_keep: true`. It removes the rows, the files, and the stored answers, and writes an audit entry. A document that another one refers to answers `409`.
11. The database refuses to delete an issued document, its payments, and its files before the date, for `jade_api` and for `postgres`, and allows it afterwards.
12. When Storage fails, the document is still there, and the same request succeeds later.
13. A NUL character anywhere in a body answers `422` with a pointer, in every operation that has a body, and in a query parameter `400`.
14. `cmd/admin create-key` prints a working key once and writes an audit entry; an unknown tenant fails.

## Consequences

**Positive**

- A tenant can answer an erasure request and an access request with one call each, and can prove the erasure without keeping the data.
- Erasing is one transaction, so no job can fail halfway.

**Negative, and how we handle it**

- Restriction is a mark and a filter, not a lock: every key of the tenant can still open a kept document. Keys with scopes would be the next step if a tenant needs one.
- A client that repeats a request from before the erasure with the same `Idempotency-Key` gets no replay any more. A repeated `POST /v1/customers` creates the customer again. The window is 24 hours.
- Art. 17(3)(b) GDPR covers duties under EU and member state law only. A Japanese tenant with customers in the EU keeps documents because of Japanese law, and must judge itself what that means for a request.
- The tenant has to tell others that got the data from it (Art. 19 GDPR). The platform sends no personal data by webhook, so it has nobody to tell.
- A whole tenant cannot be erased or exported at the end of its contract (Art. 28(3)(g) GDPR). The operator would do it by hand.
- Links in an export stop working after 5 minutes, so a client downloads the files at once.
- The demo (ADR 0023) finds its runs by its customers, `demo-*`. No visitor can erase one: the page's server calls fixed paths and holds the keys. An operator who erases one with the demo's key frees the day's runs of that customer, and older runs answer "not found". `apps/demo/scripts/seed.ts` then creates it again.

## Follow-ups

- Erasing a whole tenant, when there is a tenant that leaves.
