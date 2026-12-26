# Interview notes: slice 8, GDPR and operations

The decisions and their sources are in [ADR 0026](../adr/0026-erasure-and-export.md) for erasure and export, and in [ADR 0027](../adr/0027-operations.md) for operations.

## Erasure and export

**A customer of your client says "delete my data". What happens?**
- The client calls one endpoint. The customer's record is emptied, its drafts are deleted, and so are the copies of answers that we keep for 24 hours for repeated requests.
- Issued invoices stay. German law says 8 years, Japanese law 7. They are marked as restricted and no longer appear in normal lists.
- The answer says how many documents are kept and until when, so the client can tell the person.

**Is that legal in the EU?**
- Article 17 of the GDPR has an exception for legal duties to keep data. It names EU law and the law of member states. A German invoice is covered.
- Japanese law is not on that list. So a Japanese company with a customer in the EU has to judge that itself. The documentation says so. I am not a lawyer, and the software does not decide it.

**Who decides, you or the client?**
- The client. It knows why it has the data, so it is most likely the controller, and we process for it. We give it the tools and never answer the person ourselves.

**How do you know that nothing was forgotten?**
- I listed every table, queue, bucket, and log first. Events, the audit log, and the queues never had personal data, because earlier slices kept it out.
- A test puts a different marker into every field, erases the customer, and searches all tables for the markers. Before the erasure it checks that the search finds them, so it cannot pass by finding nothing.
- The database has a constraint too: a row that is marked as erased and still has a value is refused.

**Why not delete the row?**
- Issued invoices refer to it. It keeps only its ID and the date of the erasure.

**How is an invoice marked as restricted, if issued invoices never change?**
- It is not marked. "Restricted" is read from the customer's erasure date. So there is no exception to the rule, and a credit note made later is restricted as well.

**The customer still owes money. Do you refuse?**
- No. Recording payments is optional, so a client that does not use it could never erase anyone. The invoice stays as proof of the claim, and the answer says how many invoices are open.

**Somebody creates an invoice for the customer at the same moment.**
- Creating a draft takes a shared lock on the customer, and erasing takes an exclusive one. Either the draft is first and gets deleted, or the erasure is first and the customer does not exist any more.
- Both always lock invoices before customers, so they cannot wait for each other forever. I tested both orders by stopping one request in the middle.

**How do you prove an erasure without keeping the data?**
- The audit log has the time, the API key, the customer's ID, and the counts. No values.

**The 8 years are over. Does a job delete the invoice?**
- No. The period gets longer while a German tax assessment is open, and it is 10 years in Japan for a year with a loss. We know neither.
- So the API lists documents whose date has passed, and the client erases each one with the statement that it has no duty left to keep it.
- A trigger in the database refuses to delete an issued document before the date, for every role. A bug in the Go code cannot delete one early.

**The files are not in the database. What if deleting them fails?**
- The rows are deleted in a transaction that is still open, then the files, and then the transaction commits. If the files fail, the rows come back and the client tries again.
- The other order could leave a file that nobody knows about. That is worse, because it has a name and an address in it.

**What is in an export?**
- The customer, all documents with lines and payments, and links to the files, as JSON. That is what the GDPR calls machine-readable.
- Vercel stops an answer at 4.5 MB. A page therefore ends at 3 MB or 100 documents. Most customers fit in one page.

## Two older gaps

**What was the bug with the NUL character?**
- JSON can contain `\u0000`, and Postgres cannot store it. Every text field answered `500`. Now the validator refuses it for all operations in one place, with a pointer to the field.
- While I was there I tried a query parameter that is not valid UTF-8. That was a `500` too.

**Which follow-ups did you not build?**
- Reversing a payment. "Paid" could then become "not paid", and the promise to send `invoice.paid` exactly once would be gone. That needs a new design, not a small fix.

## Operations

**How do you know that production is broken?**
- A workflow on GitHub asks the API twice a day for six numbers: database size, file size, the oldest waiting job, failed files, dead webhooks, and failing scheduled jobs.
- If one is over its limit, the API answers 503, the workflow fails, and GitHub sends an email. No extra service, no cost.
- It is slow: up to half a day. For invented invoices that is enough. With real customers I would use a monitoring service.

**Why does the status check have its own token?**
- GitHub holds it. If it leaks there, it must not be able to start the worker.

**What did the threat model find?**
- The API had no request limit. One address could have used up the month's free calls in under three hours. It gets a firewall rule.
- My own calculation for the demo was wrong. I had counted the visits to the page, but each visit also makes the page's server call the API, up to nine times. Not 17 days, but under two. I halved the limit and check twice a day.
- The key that encrypts webhook secrets could never be thrown away. Now there is a command.
- Some things I accept and wrote down, such as API keys without scopes.

**How do you change the key that encrypts the secrets, without downtime?**
- The server can hold several keys. The first one encrypts, all of them decrypt.
- I add the new key in front and deploy. Then a command encrypts every stored secret again, in one transaction. Then I remove the old key.
- The order matters. If the command ran first, the running server could not open the secrets.

**How many requests can it take?**
- With the delay of the real network added, one server answers about 140 reads a second. Then its four database connections are busy.
- Issuing invoices stops earlier: about 20 a second for one number series.

**Why is issuing so slow, and how do you know it is not the connections?**
- I ran the same test with 16 connections instead of 4. It went from 20 to 23. So it is something else.
- It is the lock on the number series. Numbers must not have gaps, so an invoice holds the counter until its transaction is finished. After it takes the number, 16 more statements follow, each with a trip over the network.
- I could cut that to 11 easily. I did not, because 20 a second is far more than the free plan allows in a month.

**Why did you write your own load test instead of using k6?**
- A k6 script needs a URL. With the wrong one, I would attack my own production and lose the free plan for 30 days. My program starts the API itself and refuses a database on another machine.
- It sends requests at a fixed rate and does not wait for answers. Otherwise a slow server slows the test down, and the numbers look too good.

**You have no backups?**
- Correct. The free plan has none, and all data is invented. An automatic dump in a public repository would need encryption and would keep the data of people who were erased.
- I tested how to restore from a manual dump: 22 tables were identical. The files are not in a dump, but the program can make them again, and they had the same checksum.
- With real customers this would be wrong. The law tells them to keep invoices for years. The first thing I would pay for is backups.

**After a restore, people who asked for erasure are back. What then?**
- Every erasure after the dump has to be done again. The audit log says which ones. That step is in the runbook.
