# Interview notes: slice 4, webhooks

The decisions and their sources are in [ADR 0022](../adr/0022-webhook-delivery-worker.md). The format of a webhook was decided earlier, in [ADR 0009](../adr/0009-webhook-delivery.md).

**What happens between issuing an invoice and the client's server?**
- The issue transaction writes the invoice, an event, one delivery per subscribed endpoint, and a queue message for each. All or nothing.
- Every 10 seconds the database looks for waiting messages and calls the API. The API claims a delivery, signs the event, sends it, and records the result.
- If the client's server fails, the message goes back into the queue with a wait: 5 seconds, then 5 minutes, up to 24 hours. Ten attempts take about three days. Then the delivery is dead, and the client can start it again.

**How does the receiver know that the request is from you?**
- Each endpoint has a secret that only we and the client know. We compute an HMAC-SHA256 over the event ID, the time, and the body. The receiver computes the same and compares.
- The time is in the signature, so an old request cannot be sent again later.
- It is a published format, Standard Webhooks. My tests check the signature with that project's own library, so a mistake of mine cannot agree with itself.

**A client can enter any URL. What can go wrong?**
- They could enter an address inside our network, for example the cloud's metadata service, and have our server call it. This is server-side request forgery.
- **Why not check the URL when it is saved?** A host name can point to a public address today and to a private one tomorrow. So the check runs in the dialer: after DNS, right before the connection, on the address that is really used.
- It also covers private IPv4 addresses written as IPv6, redirects, and proxies.

**One receiver is slow. Who waits?**
- Before this change, everybody. The worker went through its queues one after the other with one shared time budget.
- Now the queues run at the same time, and 16 webhooks run at once. They mostly wait for the network, so this costs little CPU.
- **What if one client has a thousand deliveries to a dead server?** The next message always comes from the client that this run has served least. The thousand cannot take all 16 places.

**Exactly once or at least once?**
- At least once. If the server dies after sending and before recording, it sends again. No sender can avoid that, because the answer can get lost.
- The event ID is the same on every attempt, so the receiver can skip one it has seen.
- **What stops two workers from sending the same delivery?** The first one moves the delivery's next attempt 30 seconds ahead, under a row lock. The second one sees that nothing is due. After a crash the 30 seconds pass and the attempt is made again.

**Why not keep the transaction open while sending?**
- A receiver may take 15 seconds, and one instance has four database connections. Four slow receivers would stop the whole API.

**How are the secrets stored?**
- Encrypted with AES-256-GCM. The key is in the server's environment, not in the database, so a database dump alone does not reveal them.
- The endpoint's ID is part of the encryption. Copying one endpoint's encrypted secret to another row does not work.
- Several keys can be active, so the key can be changed step by step.

**Where did the secret almost leak?**
- Every `POST` stores its response for 24 hours, so a repeated request gets the same answer. The answer to "create endpoint" contains the secret, so it would have been stored in plain text.
- The stored copy now has `null` in its place. The rule looks at the response and not at a list of operations, so a new operation cannot forget it.
- Go's network errors contain the URL, and a URL can contain a token. So the log and the delivery list use a few fixed texts.

**What does a client do when its server was down for a week?**
- The deliveries are dead. It lists them with `status=dead` and redelivers them. It can also read the invoices through the API, because an event is only a hint that something changed.

**What would you change with more traffic?**
- A worker that runs all the time instead of a call every 10 seconds. The queue and the delivery table would stay as they are.
- Switching off endpoints that fail for days on their own. Now only `410 Gone` does that.
