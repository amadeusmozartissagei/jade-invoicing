# Interview notes: slice 7, payments, number series, and API keys

The decisions and their sources are in [ADR 0025](../adr/0025-payments-number-series-and-api-keys.md).

**How do you know that an invoice is paid?**
- There is no "paid" column. Payments are rows that are only added, and "paid" means that their sum reaches the amount due.
- An issued invoice cannot change, so a column would have needed an exception to that rule.

**How do you send "invoice paid" exactly once?**
- Recording a payment locks the invoice row first. So two payments for one invoice run one after the other.
- One payment takes the sum from below the amount due to the amount due or more. That one writes the event. Payments are positive and never removed, so there is only one such payment.
- The event is written in the same transaction as the payment. Sending it can still happen twice, and the receiver sees that from the event ID.

**What if the customer pays too much?**
- It is recorded. The money is in the bank, and refusing it would make our data wrong. No second event is sent.
- A date in the future is refused, because that is not a payment yet.

**What did you find that was wrong before?**
- An invoice with nothing left to pay, because all of it was paid in advance, read as "paid" but never sent the event. A client that waits for it would wait forever. Now it is sent when the invoice is issued.

**What happens to the payments of a voided invoice?**
- They stay. The event that tells the client about the void says how much was paid, so it knows what to give back. The money itself is not our part.

**German law says an invoice number is given only once. A unique index does that. Why more?**
- The index stops the second invoice, but only when it is issued. A failed issue gives its number back, so that there are no gaps. The next try gets the same number and fails again. That series could never go on.
- So the check runs when the series is created. `R-` and `R-2026` look different, but `R-` with the number 20261 is `R-20261`, and so is `R-2026` with the number 1.
- **The rule:** refuse it when one prefix is the other one followed by digits only.
- **How do you know that the rule is right?** A number is a prefix and then digits, so equal numbers need exactly that. A test also compares the rule with a brute-force search over thousands of random pairs.

**Can a client lock itself out by revoking its keys?**
- Not by revoking them. A key cannot revoke itself, so the key that asks always stays. A client can still lose its last key or let it expire, and then the operator has to help.
- **And two keys that revoke each other at the same moment?** Each request would look fine alone, and both keys would be gone. So these requests take a lock on the tenant's row and then check their own key again. The second one finds that it was revoked and gets a `401`.

**A key was stolen and is revoked. What can the thief still do?**
- Nothing with a new request. A request that already runs can finish, for at most ten seconds.
- It cannot create another key in that moment, because creating a key checks the own key again under the lock.
- **I found a problem here in my own older code.** Each write recorded "this key was used" at its start, and that locked the key's row until the request ended. The revocation would have waited for the thief's request. Now the use is recorded after the request.

**Why a limit of 20 keys?**
- A leaked key could otherwise create thousands, and somebody would have to find them all.

**How do you test two requests at the same time without luck?**
- A test hook stops the first request right before one of its queries, and the second request starts there. The bad order happens every time. I also removed each lock and checked that a test fails.

**How do you know that no operation is missing?**
- The handlers implement an interface that is generated from the contract, so a missing handler does not compile. A test asks for every path in the contract and fails if one has no route.
