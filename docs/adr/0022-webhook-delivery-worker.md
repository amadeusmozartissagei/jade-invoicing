# 0022. Send webhooks from the drain, in parallel, with a share for every tenant

- **Status:** Accepted. [ADR 0025](0025-payments-number-series-and-api-keys.md), K1, adds a second name for the secret to V3. [ADR 0023](0023-public-demo.md), D10, limits the endpoints of a tenant.
- **Date:** 2026-12-26
- **Decided by:** The AI coding agent, under the roadmap Hamza Pratama delegated on 2026-12-26; for his later review.

## Context

ADR 0009 fixed what a webhook looks like: Standard Webhooks signatures, payloads without personal data, ten attempts over about three days, `410` disables the endpoint. ADR 0016 writes an event, a delivery row, and a queue message for each subscribed endpoint. Nothing sent them, and none of the endpoint operations in the contract existed. Slice 4 of the [roadmap](../roadmap.md) builds both. This ADR records what ADR 0009 left open.

Facts that shape the design:

- The drain runs in one Vercel function. `pg_net` gives up on it after 25 s, and the server stops writing after 30 s (ADR 0017, D4). Vercel's own limit on Hobby is 300 s, with 2 GB of memory, 1 vCPU, and 1,024 file descriptors shared by all requests of an instance ([limits][vercel-limits], updated 2026-12-11). The page names no default duration for Go, so nothing here relies on more than the 23 s that PDFs already use.
- Waiting for I/O does not count as active CPU, but memory is billed while it waits ([pricing][vercel-pricing], updated 2026-12-16).
- The drain worked through its queues one after the other with one shared budget. One receiver that takes 15 s to time out would have used all of it, before any PDF.
- The pool has 4 connections per instance (ADR 0012). A transaction must not stay open while a receiver thinks.
- The specification asks for a timeout of 15 to 30 s, no redirects, and protection against requests to internal addresses ([Standard Webhooks][sw], checked 2026-12-26).

## Decisions

### V1. The endpoint operations are the ones in the contract

Create, list, get, update, rotate the secret, list deliveries, redeliver. There is no delete and no test event, as [api.md](../design/api.md#webhook-endpoints-and-deliveries) decided: deliveries refer to their endpoint, and an endpoint is switched off with `enabled: false`. Each change is audited with field names only.

The URL must use `https`, port 443, and hold no user name or password. An address that is private is refused right away when the URL names it as a number; a host name is checked when a connection is made (V8).

The contract had a bug that only a real response could show: `WebhookEndpointCreated` combined a closed schema with the secret, so no response could ever match it. The fields are now a shared base, as for the seller profile.

### V2. Secrets are encrypted in Go with AES-256-GCM and a list of keys

`JADE_WEBHOOK_KEYS` holds one or more keys as `<id>:<base64 of 32 bytes>`, separated by commas. The first one encrypts. All of them decrypt, chosen by the `secret_key_id` stored beside the secret. To change the key, put the new one first and keep the old one until no row names it.

The endpoint's ID is authenticated together with the secret. A ciphertext copied to another row does not open.

**Rejected:** Supabase Vault, as in ADR 0007, D8: every reader of the view gets plain text, and the API role would have to be one.

### V3. A repeated request gets the response without the secret

The stored copy of a response has `secret: null` and `secret_redacted: true`, as [api.md](../design/api.md#idempotency-a3) planned. A client that lost the first response rotates the secret.

The idempotency middleware does this for every response body with a `secret_redacted` member, not for a list of operations. An operation that follows the schema cannot forget it. If the body cannot be redacted, the request fails and nothing is stored.

### V4. Without a key the API starts, and creating an endpoint answers `503`

`503 webhooks_unavailable` for create and rotate, with the variable's name in the log. All other operations work. The queue is not read, so waiting deliveries keep their attempts (ADR 0017, D10). `500` was the alternative; it says "unexpected", and this is a known state that the operator can end.

### V5. Queues are drained at the same time, and tenants take turns

- **Each queue has its own workers.** PDFs and XRechnungen: one at a time each, as before. Webhooks: 16 at once, because they mostly wait. A slow receiver cannot delay a PDF, and a long render backlog cannot delay a webhook.
- **One end for all.** A drain still ends within 23 s. A queue whose messages may take longer stops starting them earlier: a delivery may take 17 s (15 s for the receiver, 2 s for the database), so none starts after 6 s.
- **The next message comes from the tenant this drain has served least,** and among those the oldest. `pgmq.read` only knows the oldest, so a tenant with a thousand deliveries to a dead receiver would take all 16 workers for every drain. The statement is `pgmq.read`'s own with another order. It holds for every queue, so one tenant's thousand invoices no longer hold up another's PDF either.
- **A panic in a handler fails its message.** The handlers left the request's goroutine, so the server's own recovery no longer covers them.

Overlapping drains are normal: `pg_cron` calls every 10 s while a message waits. A message that arrives while all workers are busy is served by the next drain, first among equals.

**Rejected:**

- Putting messages of a busy endpoint back. Each look counts as an attempt in `pgmq`, the mistake ADR 0019 removed.
- A second endpoint and a second `pg_cron` job for webhooks. It doubles the calls on a free plan and solves nothing that parallel queues do not.

This changes ADR 0019, R1: the drain still reads one message at a time per worker, and only what it starts.

### V6. An attempt is claimed, sent without a transaction, and then recorded

1. In one transaction: lock the delivery, stop if it is not `pending` or not due, and move `next_attempt_at` 30 s ahead. This is a lease: a second message for the same delivery finds it not due and waits.
2. Sign and send, with no transaction open.
3. In a second transaction: add the attempt to the log and update the delivery.
4. The drain archives the message, or hides it until the next attempt.

A crash between any two steps is safe. After step 2 the receiver may get the event twice, which "at least once" allows and `webhook-id` lets it detect. After step 3 the message comes back, and the delivery says that nothing is due.

Attempts are counted in the delivery, not by `pgmq`. A message that is read 25 times without the delivery ending (crashes, database errors) is given up, and its delivery becomes `dead`, so none stays `pending` with nothing working on it.

### V7. What counts as an answer

- **Success** is any `2xx`. The body of a response is never read or stored, and its headers may take 16 KB. A receiver's answer can hold anything, personal data included.
- **The error text is ours.** `last_error` is one of a short list ("no answer within 15 seconds", "response status 503", "address not allowed"). Go's own errors contain the URL, and a URL can contain a token, so they reach neither the database nor the log.
- **`Retry-After`** counts in seconds or as a date, when it asks for more than the schedule, up to 24 h.
- **A disabled endpoint gets nothing.** A delivery that falls due while its endpoint is disabled becomes `dead`, and the client can redeliver it later. One that falls due after the endpoint is enabled again is sent. So `410` disables the endpoint in the transaction that records the answer, and the other deliveries stop without a mass update. If the client changed the URL while the request ran, the `410` belongs to the old URL and disables nothing.
- **A URL change** applies to waiting deliveries too: the URL is read at each attempt.
- **Rotating twice within 24 h** drops the oldest secret. Two signatures are the most a delivery carries.

### V8. The address is checked when the connection is made

The dialer's `Control` hook runs after DNS, with the address the socket is about to connect to. A name that answers with a public address first and a private one later is refused at the second answer.

- **IPv4:** refused when it is in a block that the [IANA registry][iana4] lists as not globally reachable. Those are not only the private ones: also shared address space (`100.64.0.0/10`), `0.0.0.0/8`, test networks, and the reserved `240.0.0.0/4`. Multicast is refused as well.
- **IPv6:** only `2000::/3` is allowed, which is all that is assigned for global use, minus the [special blocks][iana6] inside it. Among those are `2002::/16` and Teredo, which carry an IPv4 address in themselves. Loopback, `fc00::/7`, `fe80::/10`, and NAT64 (`64:ff9b::/96`) lie outside it.
- **IPv4 written as IPv6** (`::ffff:127.0.0.1`) is judged as IPv4.

No proxy from the environment, no redirects, and a new connection for each attempt, so each attempt passes the check.

### V9. The schedule asks for a drain when any queue has a message

`app.request_queue_drain()` had the names of the queues in its body, and slice 2 had just replaced it to add one. Slices 2 and 4 were built at the same time, so the later migration could have silently stopped the other slice's queue. The function now goes through the queues that `pgmq` lists.

### V10. Signatures are checked by someone else's code

The tests verify every request with the Go library of the Standard Webhooks project ([`libraries` v1.4.2][swlib], MIT, no dependencies of its own). It is imported by tests only, so it is not in the deployed binary.

## Acceptance criteria

Each one has a test that fails without the rule.

1. Creating an endpoint returns `201`, a `Location`, and a `whsec_` secret of 32 bytes. Reading and listing never return the secret. Another tenant's endpoint is `404`. The changes are audited without values.
2. The database holds the secret only encrypted. A ciphertext moved to another endpoint does not open. A secret made with an older key works after a new key was put first.
3. Repeating a create or a rotate returns the same response with `secret: null` and `secret_redacted: true`. No row of `idempotency_keys` contains the secret.
4. A URL with another scheme, another port, credentials, or a private address in numbers is refused with a field error.
5. Without a key, create and rotate answer `503 webhooks_unavailable` and change nothing. The other operations work, and the queue is not read.
6. A patch changes only what it names. Enabling clears `disabled_reason`. A patch that changes nothing writes nothing.
7. The reference library accepts each delivery: with the secret, with both secrets during a rotation, and only with the new one afterwards. The body is the event's payload, and `webhook-id` is the event's ID on every retry.
8. Only `2xx` is a success. A redirect is a failure and is not followed. A receiver that does not answer costs 15 s and no more. Nothing of a response body is stored.
9. The ten attempts follow the schedule with at most 10% jitter, `Retry-After` can only lengthen a wait, and the tenth failure makes the delivery `dead`.
10. `410` disables the endpoint with a reason and an audit entry, and ends the delivery. Deliveries that fall due while an endpoint is disabled are not sent and become `dead`.
11. No connection is made to an address of V8's list, also when a name first answers with a public address, and also for IPv4 in IPv6.
12. A message that comes back early sends nothing. A delivery whose message is read too often becomes `dead`.
13. A receiver that hangs delays neither a PDF nor another tenant's delivery, and the drain still ends on time.
14. `app.request_queue_drain()` calls the drain for a waiting delivery.
15. Only a `dead` delivery of an enabled endpoint can be redelivered. The schedule starts over, and the attempt log goes on.
16. An endpoint's deliveries can be listed, filtered by status, and paged.
17. The server's log has no URL, secret, payload, or response body of a delivery.

## Consequences

**Positive**

- A client can go from "issue an invoice" to a verified event on its own server without polling.
- Slow work of one kind no longer delays the other. The XRechnung queue of slice 2 got its own worker without a change.
- A new queue needs no change to the schedule, and a new operation with a one-time secret needs none to the idempotency code.

**Negative, and how we handle it**

- **The migration must be pushed before the code is deployed.** `/readyz` reports it if it is not. It is additive: the version that runs now keeps working.
- **`JADE_WEBHOOK_KEYS` is one more secret to keep.** If it is lost, each client has to rotate its secret. There is no command yet that encrypts stored secrets with a new key; a rotation by the client does it.
- **The drain reads `pgmq`'s table with its own statement.** An upgrade of `pgmq` that renames a column would break it. Local runs and CI use the version that production has.
- **A slow receiver holds a function's memory for 15 s.** Many of them for hours would use a noticeable part of the monthly 360 GB-hours. `410` is the only automatic stop; see the follow-ups.
- **Deliveries to more than 16 dead receivers at once** can fill a drain. The next drain starts 10 s later and serves tenants in turn, and failed messages wait longer each time.
- **The body is `jsonb` written as text.** Its key order differs from the one Go wrote, but is the same for each attempt, and the signature covers the bytes that are sent.

**How it was checked**

- **Where the tests are.** 1 to 6, 15, and 16 in `internal/httpserver/webhooks_test.go`; 7 to 13, 15, and 17 in `internal/httpserver/deliver_test.go`; 2, 4, 7 to 9, and 11 also in `internal/webhook`; 13 also in `internal/worker/worker_test.go`; 14 in `internal/httpserver/files_test.go`.
- **Mutation check.** 83 mutations, each with a run of the same tests on the unchanged code. All fail a test. Two passed at first: a queue with long messages that starts them until the end of the drain, and a response body that is read. Their tests were too weak and were fixed.
- **The real network, once by hand.** The production sender reached `example.com` (`405`, as expected for a `POST`), and refused an expired certificate and an unknown host with the fixed texts. The automatic tests make no request to the internet.

## Follow-ups

- **Slice 5** needs a limit on endpoints per tenant before strangers can create them. Without one, a tenant could point many endpoints at one victim.
- **Switching off endpoints that fail for days.** The specification recommends it. Now a dead endpoint costs ten attempts for each event.
- **A command that encrypts stored secrets with the newest key,** when a key has to go before the clients have rotated.
- **Active CPU per drain with real deliveries** is still to be measured, as ADR 0003 asks, once there is a receiver to deliver to.

[vercel-limits]: https://vercel.com/docs/functions/limitations
[vercel-pricing]: https://vercel.com/docs/functions/usage-and-pricing
[sw]: https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md
[swlib]: https://pkg.go.dev/github.com/standard-webhooks/standard-webhooks/libraries@v1.4.2
[iana4]: https://www.iana.org/assignments/iana-ipv4-special-registry/iana-ipv4-special-registry.xhtml
[iana6]: https://www.iana.org/assignments/iana-ipv6-special-registry/iana-ipv6-special-registry.xhtml
