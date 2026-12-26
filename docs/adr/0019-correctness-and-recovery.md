# 0019. Read one snapshot, date Japanese returns by the return, and make a failed file visible and repeatable

- **Status:** Accepted. R1 is amended by [ADR 0022](0022-webhook-delivery-worker.md), V5: one message at a time per worker, and tenants take turns.
- **Date:** 2026-12-26
- **Decided by:** The AI coding agent, under the roadmap Hamza Pratama delegated on 2026-12-26; for his later review.

## Context

The project evaluation of 2026-12-26 ([evaluation](../research/2026-12-26-project-evaluation.md)) and the review of the roadmap by two other models found defects in code that already worked for the common case. Slice 1 of the [roadmap](../roadmap.md) fixes them:

1. The drain reads five messages at a time, and `pgmq` counts an attempt when a message is read. Under slow renders, messages at the end of a batch lost attempts without being started.
2. `GET` reads an invoice, its lines, and its breakdown with separate statements. Under `read committed` each statement sees its own snapshot, so a concurrent `PATCH` could give old totals with new lines.
3. Voiding a Japanese invoice copied its supply date to the credit note, and the PDF printed it as the date of the return.
4. The PDF printed the total in bold that has the tax added, not the amount to pay, when there was a prepaid amount.
5. A file whose render used all attempts left a log line and an empty list, and nothing could try it again.
6. A client could clear the buyer reference (BT-10) of a German draft and issue it without one.

What the National Tax Agency says about the third one, from the Q&A whose copy the repository pins ([sources](../domain/japan-qualified-invoice.md#sources)):

- A return invoice states two dates: the day the return or discount is made, and the day of the original sale. A period, such as a month, is accepted for the original sale. [NTA-QA-FULL 問60, 問61]
- A return is taxed at the rate of the original sale. [NTA-QA-FULL 問29]

## Decisions

### R1. The drain reads one message at a time

`Drainer` reads a message, handles it, and only then reads the next. A read message is always a started one, so `read_ct` counts attempts and nothing else. The cost is one more query per message, which is small beside a render.

**Rejected:** keeping the batch and giving the attempts back with `set_vt`. `pgmq` has no call that lowers `read_ct`.

This changes ADR 0017, D4.

### R2. A `GET` runs in one read-only snapshot

`GET` requests under `/v1` run in `db.InTenantSnapshot`: a `repeatable read`, `read only` transaction. All queries of a request see the database as it was at the first one. A read-only transaction of this level never fails with a serialization error ([PostgreSQL 17, 13.2.2][pg-rr]), so there is nothing to retry.

The API key's `last_used_at` cannot be written there. Within the snapshot, a `GET` only asks whether the key's use is due to be recorded. The write follows in a transaction of its own, after the answer is complete, at most once a minute per key as before. If it fails, the request is still answered and the failure is logged.

**Rejected:**

- `repeatable read` with the write inside. When two requests of one key overlap and the use is due, one of them fails with a serialization error.
- One SQL statement per document that returns lines and breakdown as JSON. It is a snapshot too, but every future read would have to remember the rule, and the decimals would travel through JSON.

`POST`, `PATCH`, and `DELETE` keep `read committed`: they lock the invoice row before they read its children.

This changes ADR 0012 for `GET`.

### R3. The supply date of a Japanese credit note is the date of the return

Return date and original transaction date are two facts, and the schema already has a place for each:

| Fact | Where |
|---|---|
| Date of the return (返還等の年月日) | `supply_date` of the credit note |
| Date or period of the original sale (元の取引年月日) | `supply_date` or the supply period of the preceding invoice, which cannot change any more |

So no column is added, and the PDF, which already prints both, becomes right.

- **Void** gives the credit note the day of the void, in the tenant's time zone, and no period.
- **A credit note the client creates** needs a `supply_date` to be issued. A period alone gives `409 invoice_incomplete` at `/supply_date`.
- **Its rates** must be rates of the preceding invoice's breakdown. Checking them against the date of the return would be wrong once a rate changes: food sold at 8% before 1 April 2027 and returned after it is still 8%, while a new sale is 1% ([Japan note](../domain/japan-qualified-invoice.md#tax-rates)).
- **Germany** keeps its behaviour. A voided German invoice's credit note repeats the original's supply date, and a credit note's rates are checked against its own date. A test pins both.

**Rejected:** a new field `return_date`. It would leave `supply_date` on a Japanese credit note with no meaning of its own.

This changes ADR 0016 for Japanese voids and ADR 0015's rate check for Japanese credit notes.

### R4. The amount to pay is the bold total

The view model marks the last total as the one to pay, and the template prints that one in bold: the amount due when something was prepaid, the total with tax otherwise. The template no longer counts rows.

### R5. A file has a job until it exists

A new table, `app.invoice_file_jobs`, holds one row per document and kind of file, from issue until the file exists.

| Status in `GET /files` | Where it comes from |
|---|---|
| `pending` | a job with status `pending`, whose message is in the queue of its kind |
| `ready` | a row in `invoice_files` |
| `failed` | a job with status `failed`: all attempts were used |

- **One source per state.** `ready` is not stored in the job. The job is deleted in the transaction that inserts the file. If both exist, which the previous version of the API can cause during a deployment, the file wins.
- **The failure is recorded before the message leaves the queue.** A queue has a `GivenUp` hook that runs before the message is archived. If it fails, the message stays and comes back, so a file is never `pending` with nothing working on it.
- **No cause for clients.** The response has the kind and the status. The cause is in the server's log.
- **The contract only grows.** The response of `GET /v1/invoices/{id}/files` gains `statuses`, a list of `kind` and `status`. `data` still lists the files that are ready, each with a URL, so a client that reads only `data` sees no change.
- **Per kind.** The table, the statuses, and the retry work for any kind. A new kind adds its queue to `worker.queueOf`, a `requestFile` call at issue, and a `worker.Queue`.

**Rejected:**

- A `status` column on `invoice_files`. Those rows are insert-only and prove what was archived; a row that changes from pending to ready would weaken that. Its path, size, and hash would also have to become nullable.
- Reading the state from `pgmq`'s tables. They have no row-level security, and archived messages are not meant to be kept for good.
- Failed files as entries in `data`. They have no URL, and `url` is required there.

This changes ADR 0017, P2.

### R6. An operator queues failed files again with `admin requeue-files`

`go run ./cmd/admin requeue-files -invoice ID` queues the failed files of one document, and `-all` those of every tenant, after an outage. For each file it sets the job to `pending`, sends a new message with all attempts, and writes an `invoice_file.requeue` audit entry, in one transaction.

Only a failed job is queued, so repeating the command does nothing. A second file for the same document and kind cannot appear even with two messages: the handler stops when the file exists, and `unique (invoice_id, kind)` keeps the first row.

**Rejected:** an API endpoint for clients. A client cannot fix the cause of a failure, and a loop of retries would use the free tier's compute.

### R7. A German document without a buyer reference gets `-` when it is issued

`-` is what a new German draft gets when neither the client nor the customer has a reference ([BMF-FAQ Q6](../domain/germany-e-invoicing.md#sources)). A client that sets the field to `null` or to an empty string says "I have none", which `-` expresses, so issue fills it and does not ask again. The customer's default is not used at this point, because the client may have removed it on purpose.

This is decided here and not left to slice 2, because an issued document cannot be repaired: each one issued without a reference could never become an XRechnung. Slice 2 still decides what else an XRechnung needs.

## Acceptance criteria

Each one has a test that fails without the change.

1. A drain that runs out of time leaves the messages it did not start unread, with all their attempts.
2. A `GET` of one invoice, and of the list, that overlaps a `PATCH` returns the old version or the new one, never a mix.
3. A `GET` succeeds while another request of the same key records its use, and also when its own use cannot be recorded. The use is still recorded once a minute.
4. Voiding a Japanese invoice gives a credit note whose supply date is the day of the void, without a period. The PDF shows that day and the original's date. A German void keeps the original's date.
5. A Japanese credit note without a supply date is not issued: `409 invoice_incomplete` with `required` at `/supply_date`, also when it has a period.
6. A Japanese credit note accepts exactly the rates of the invoice it credits, whatever its own date. A German one is checked against its own date, as before.
7. The amount to pay is the only bold total, with and without a prepaid amount, in both languages.
8. `GET /files` shows `pending` after issue, `ready` once the file exists, and an empty list for a draft. `data` holds ready files only.
9. A file is `failed` after its last attempt, also when that attempt died without an answer. The response has no error text. The failure is recorded before the message is archived. A file that exists is never `failed`.
10. `requeue-files` makes a failed file `pending`, and the next drain makes exactly one file. Doing it again, or for a file that is not failed, does nothing. Other documents are not touched.
11. `requeue-files` needs either one document or `-all`.
12. A German document issued with a `null` or empty buyer reference has `-`. A Japanese one stays without.

## Consequences

**Positive**

- A client can tell a file that is still being made from one that needs the operator, for every kind of file to come.
- An outage of Storage or of the renderer costs one command afterwards, not the files.
- Reads need no care in each handler: a new `GET` is consistent because it is a `GET`.

**Negative, and how we handle it**

- **The migration must be pushed before the code is deployed.** `/readyz` reports it if it is not (ADR 0018, W4). The migration is additive, so the version that runs now keeps working with it.
- **Documents issued between the migration and the deployment have no job.** Their list of statuses is empty until the file exists. If the render fails for good, the hook inserts the job as `failed`.
- **Documents issued before this change keep what they have.** The migration gives those without a PDF a job: `pending` when a message waits, `failed` when none does, so `requeue-files -all` renders them. A Japanese credit note already issued by a void keeps the wrong date, because issued documents cannot change.
- **A `GET` that records the key's use needs a second short transaction**, at most once a minute per key.
- **`requeue-files` needs the `postgres` connection**, so only the operator can run it.

**How it was checked**

- **Where the tests are.** 1 and 8 to 10 in `internal/httpserver/files_test.go`; 2 and 3 in `internal/httpserver/snapshot_test.go`; 4 to 6 and 12 in `internal/httpserver/issue_test.go`; 7 in `internal/invoicepdf/invoicepdf_test.go`; 11 in `cmd/admin/main_test.go`. The migration's backfill was tried on a database with 244 issued documents: 1 became `pending`, 231 `failed`, and the 12 with a PDF got no job.
- **Mutation check.** 33 mutations, each in a copy whose tests passed before it.
  - 32 fail a test. One of them passed at first: `requeue-files` with both `-invoice` and `-all` ended with the same exit code for the missing database URL, which hid that the arguments were accepted. The test now tells the two apart.
  - One cannot change the outcome: without the check for a missing target, the empty document ID is refused as not being a UUID.

## Follow-ups

- **Slice 2** adds the kinds `xrechnung` and `zugferd` to the queue and to issue.
- **The 1% food rate from 1 April 2027** needs a row in `app.tax_rates` and a reduced-rate mark (※) on the PDF for 1% as well as 8%. Not in this slice: the rate table and the mark are the same for all documents, not only returns.
- **German credit notes and a change of rate.** Their rate is checked against their own supply date, which a client normally copies from the original. Whether they should also use the original's rates needs a German source first.

[pg-rr]: https://www.postgresql.org/docs/17/transaction-iso.html#XACT-REPEATABLE-READ
