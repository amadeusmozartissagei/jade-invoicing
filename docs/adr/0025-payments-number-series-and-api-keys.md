# 0025. Record payments as facts, refuse series that could repeat a number, and never revoke a tenant's last key

- **Status:** Accepted
- **Date:** 2026-12-26
- **Decided by:** The AI coding agent, under the roadmap Hamza Pratama delegated on 2026-12-26; for his later review.

## Context

Seven operations of the contract had no code: record and list payments, create and list number series, and create, list, and revoke API keys. Slice 7 of the [roadmap](../roadmap.md) builds them. The tables, the database's own checks, and the shape of each request exist since ADR 0008 and ADR 0011. This ADR records what they left open.

Facts that shape the design:

- An invoice number is given once: "eine fortlaufende Nummer mit einer oder mehreren Zahlenreihen, die zur Identifizierung der Rechnung vom Rechnungsaussteller einmalig vergeben wird", § 14 Abs. 4 Nr. 4 UStG ([source][ustg14], checked 2026-12-26; also in [germany-e-invoicing.md](../domain/germany-e-invoicing.md#required-items-pflichtangaben)). Several series are allowed. Japan's list of required items has no number ([japan-qualified-invoice.md](../domain/japan-qualified-invoice.md)); the platform numbers its documents the same way.
- The database refuses a second document of a tenant with the same number (`unique (tenant_id, number)`). A failed issue gives its number back, so that numbers have no gaps (ADR 0007, D6).
- "Paid" is not stored. It is derived from the sum of the payments (ADR 0007, D9).
- A request runs in one transaction of at most 10 seconds (ADR 0012).

## Decisions: payments

### P1. A payment is a fact, so an overpayment is accepted

A customer can pay twice, or round up. The client records what is on its bank statement, and `amount_paid` may be more than `amount_due`. The only limit is that the sum stays an amount the API can write: 16 digits before the decimal point.

**Rejected:** refusing it with a `409`. The money arrived all the same, and the client would have to record a smaller amount than its bank did.

### P2. The date may be before the issue date, but not in the future

Money can arrive before the invoice is issued, and an issued invoice cannot change any more to show it as prepaid. A date after today is a mistake or a plan, not a payment. "Today" is the tenant's day, as for the issue date.

### P3. Only an issued invoice or corrected invoice takes payments

Drafts, credit notes, and voided or corrected documents answer `409 payment_not_allowed`. The invoice row is locked before its status is read, so a void and a payment at the same time end in an order: either the payment is refused, or it was there before the void.

### P4. `invoice.paid` is sent by the payment that reaches the amount due

Under the lock, the payment for which the sum was below `amount_due` before and is not below it afterwards writes the event. Payments are only ever added and are positive, so there is exactly one. Later payments send nothing.

### P5. An invoice with nothing left to pay sends `invoice.paid` when it is issued

The prepaid amount can cover the whole total, or the total can be zero. Such an invoice already read as `paid`, and no payment would ever have sent the event. A client that waits for it would wait forever. Now `payment_status: paid` always means that one event was sent.

A prepaid amount above the total stays allowed, with a negative `amount_due`. This closes the question that ADR 0015 and ADR 0016 left open: the customer has a credit, which is a fact too, and EN 16931's formula for the amount due (BT-115, total minus paid amount) has no lower limit ([BR-CO-16](../domain/germany-en16931-calculation.md)).

### P6. Voiding keeps the payments, and a credit note is not one

- **Void.** Voiding a paid invoice is allowed. Its payments stay on it, with `amount_paid` and `payment_status` as they were, and `invoice.voided` carries both. `amount_paid` is then what the client has to give back. The credit note is for the full amount and has no payments and no payment status of its own.
- **Credit note.** It changes neither `amount_due` nor `payment_status` of the invoice it credits. An invoice over 119.00 with a credit note over 11.90 and a payment of 107.10 stays `partially_paid`.

The second point is a limitation, chosen on purpose. Counting credit notes would make a void "pay" the invoice it cancels. It would also make "paid" change without a payment, while the contract and the glossary say that payments reach the amount due. It is a follow-up.

`external_ref` is not unique: one bank transfer can pay several invoices. A repeated request is what `Idempotency-Key` is for.

## Decisions: number series

### N1. A series that could repeat a number is refused when it is created

A number is a prefix and then only digits. Two series can give the same number only when their prefixes are equal, or when the longer one is the shorter one followed by digits: `R-` with counter `20261` and `R-2026` with counter `1` are both `R-20261`. Padding does not help, because the counter grows past it.

The second invoice with that number would fail at issue. It would give its number back, so the next try would fail as well, and the series could never go on. So the check runs when the series is created: `409 conflict_series_prefix`, with the name of the other series.

The check is a little too strict. It ignores that a counter does not start with a zero, so it refuses `R-` next to `R-0`. The rule stays short enough to explain in one sentence.

The `default` series has no prefix, so a prefix of digits only always collides with it. A year needs a separator: `2026-`.

**Rejected:**

- Comparing only equal prefixes, which misses the case above.
- Letting the database find it at issue. That is too late, as described.
- Fixing the width of the counter. The series would end at 9,999.

### N2. Prefixes are letters, digits, and `.` `_` `/` `-`

The number is printed, written into XML, and typed by customers into a bank form. The contract allowed any 40 characters, line breaks included. More characters can be added later; taking some away would break clients.

### N3. The series of a tenant are changed one request at a time

The rule is about all rows of a tenant, so two requests at the same time could each miss the other's series. Creating a series locks the tenant's row first (`for no key update`, which does not block the foreign keys of other inserts).

There is no limit on the number of series, no editing, and no delete. A new year is a new series.

## Decisions: API keys

### K1. The full key is in one response

As for webhook secrets (ADR 0022, V3), the stored copy of the response has `key: null` and `secret_redacted: true`. The redaction now knows two names for the secret, `secret` and `key`. A response that says it has a secret under any other name still fails.

### K2. A tenant has at most 20 active keys

Active means neither revoked nor expired. The 21st answers `409 limit_reached`. Without a limit, one leaked key could make thousands of others, and somebody would have to find and revoke each. Twenty is one key per service with room to replace each. The code is general, because other limits per tenant will need one.

### K3. The key that asks cannot be revoked, so one always stays

`409 cannot_revoke_current_key` was in the contract. It also answers the question about the last active key: that key is the one that asks.

One case remained. Two keys that revoke each other at the same time would leave none. So creating and revoking keys lock the tenant's row, and then read their own key again. The second request finds its key revoked and gets the same `401` as any request with that key.

**Rejected:** letting a key revoke itself when others are active. A client that rotates its key can use the new one to revoke the old one, which also proves that the new one works.

### K4. A request that is already running may finish, but not manage keys

- **It finishes.** Every request that starts after the revocation gets `401`. One that passed the check before is stopped by nothing, for at most 10 seconds. Checking again at the end of every request would cost a query and leave a smaller gap, not none.
- **It cannot create or revoke keys.** Otherwise somebody with a stolen key could make a successor in the moment of its revocation. The second read from K3 prevents it.
- **The revocation does not wait for it.** A write used to record the key's use at its start, which locked the key's row until the request ended. Whoever used the stolen key could have held up its revocation. Every request now records the use after its own transaction, as reads do since ADR 0019.

The last point changes ADR 0012 and ADR 0014: a write records the key's use in a transaction of its own, after the commit and only after a success. If that fails, it is logged, and the client still gets its answer.

### K5. An expiry must be in the future

A key that is already expired is a mistake in the request. An expired key gets the same `401` as an unknown one, as before. A key can be given an expiry only when it is created.

## Decision: every operation has a handler

The handlers no longer embed the generated interface, so an operation without a handler does not compile. A test asks for every path and method of the contract and fails if one has no route.

## Acceptance criteria

Each one has a test that fails without the rule.

1. A payment is recorded once, also when the request is repeated. It appears in the list, oldest first, and changes `amount_paid` and `payment_status`. It is audited without values, and its reference is not in the log.
2. `invoice.paid` is written once and delivered to subscribers, also with several payments at the same time.
3. An overpayment is recorded and sends no second event. A sum over 16 digits is refused.
4. The amount must be positive and fit the currency. The date must not be after today in the tenant's time zone, and may be before the issue date. All errors are listed together.
5. A draft, a credit note, and a voided or corrected document answer `409`, also when the void commits while the payment arrives. An unknown invoice and another tenant's are `404`.
6. A voided invoice keeps its payments, and the event says how much was paid. A credit note changes neither the amount due nor the payment status.
7. The prepaid amount is not a payment. An invoice with nothing left to pay is `paid` at issue and sends `invoice.paid` once. A credit note never does.
8. A new series starts at 1, numbers the invoices that name it, and appears in the list after the `default` one. The change is audited.
9. A code that exists is refused, and so is a prefix that could repeat a number, whichever series came first and also when both are created at the same time. Prefixes that pass never give the same number. Other tenants are not affected.
10. A prefix with other characters, or longer than 40, and a padding outside 1 to 12 are refused.
11. A created key works. The list has its public prefix, never the key. An expiry in the past is refused, and an expired key does not work.
12. A repeated create returns `key: null`. The database and the log do not contain the secret.
13. After a revocation the key gets `401`. Revoking it again changes nothing. A key cannot revoke itself, an unknown one, or another tenant's.
14. Of two keys that revoke each other at the same time, one stays.
15. The 21st active key is refused, also when two requests want the last place. A revoked or expired key makes room.
16. A running request finishes after its key was revoked, and the revocation does not wait for it. It cannot create or revoke keys.
17. Every operation of the contract is routed.

## Consequences

**Positive**

- All 29 operations of the contract work.
- No migration, no new variable, and no new dependency. The code can be deployed as it is.
- A client can replace its key without the operator.

**Negative, and how we handle it**

- **A mistaken payment cannot be taken back.** Payments are never changed (ADR 0007, D9). Until there is a reversal, the client voids the invoice or keeps the note on its side.
- **An invoice settled by a payment and a credit note stays `partially_paid`** (P6). The contract says so.
- **`invoice.paid` and `invoice.issued` can arrive in either order** when an invoice is paid at issue. That holds for all events: each carries the invoice as it was.
- **A tenant whose only key is lost still needs the operator,** and `cmd/admin` cannot make a key for an existing tenant yet. The same holds when the key that stayed has an expiry and nobody replaces it in time.
- **A write makes one more small transaction per key and minute,** to record the key's use.
- **Invoices that were issued with nothing left to pay before this change** have no `invoice.paid` event. None is written afterwards.
- **The contract got stricter in two places:** the characters of a prefix, and the shape of `ApiKeyCreated`. Neither operation existed before, so no client is affected. `ApiKeyCreated` had the same mistake as the webhook endpoint (ADR 0022, V1): a closed schema combined with the key, which no response could match.

**How it was checked**

- **Where the tests are.** 1 to 7 in `internal/httpserver/payments_test.go`, 8 to 10 in `number_series_test.go`, 11 to 16 in `api_keys_test.go`, 12 also in `webhooks_test.go` (`TestRedactSecret`), and 17 in `routes_test.go`. The races are forced: a hook runs the second request right before a chosen query of the first.
- **The rule N1** is also compared with a brute-force search over 3,000 random pairs of formats.
- **Mutation check.** 52 mutations, and each fails a test. Two passed at first: a `401` without its `WWW-Authenticate` header, and a write that does not record the key's use. Both rules had no test and got one.

## Follow-ups

- **Reverse a payment** that was recorded by mistake or bounced, as a new row that refers to it.
- **Count credit notes toward what is still owed,** as a separate derived field, so that `payment_status` keeps its meaning.
- **`cmd/admin create-key`** for a tenant that lost its last key.
- **Text with a NUL character (`\u0000`) answers `500`** in every operation that stores free text, since the first one: Postgres cannot hold it. It should be a `422`, in one place for all operations.
- **A limit on number series,** if a tenant ever makes enough of them for the check to be slow.

[ustg14]: https://www.gesetze-im-internet.de/ustg_1980/__14.html
