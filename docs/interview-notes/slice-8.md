# Interview notes: slice 8, GDPR and operations

The decisions and their sources are in [ADR 0026](../adr/0026-erasure-and-export.md).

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
