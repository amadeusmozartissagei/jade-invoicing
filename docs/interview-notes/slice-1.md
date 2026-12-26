# Interview notes: slice 1, correctness and recovery

The decisions and their sources are in [ADR 0019](../adr/0019-correctness-and-recovery.md).

**How can a `GET` return wrong data when every write is a transaction?**
- The read was not one. It ran three queries: the invoice, its lines, its tax breakdown. Under `read committed`, each query sees the newest committed data. A `PATCH` that commits between the first and the second gives old totals with new lines.
- **The fix:** a read runs as `repeatable read, read only`. All its queries see the database as it was at the first one.
- **How do you test a race without luck?** A test hook runs before a chosen query and does the whole `PATCH` there. The bad interleaving then happens every time.

**Why not use `repeatable read` everywhere?**
- A transaction that writes can then fail with a serialization error and needs a retry. The writes here lock the invoice row first, so they do not need it.
- That is also why recording "this API key was used" moved out of the read. Inside the snapshot, two requests of the same key would sometimes fail each other.

**Your queue has a limit of five attempts. What went wrong with it?**
- `pgmq` counts an attempt when a message is read, not when the work starts. The worker read five at a time and stopped after 15 seconds. With slow renders, the last messages of a batch were counted and never started. After five such rounds they would have been given up without one try.
- **The fix:** read one message, do it, read the next. One more query per message is cheap next to rendering a PDF.

**What happens when a PDF fails for good?**
- The client sees `failed` in `GET /files`, next to `pending` and `ready`. It does not see why, because the cause can contain internal details.
- The operator reads the log, fixes the cause, and runs `admin requeue-files`.
- **Can that create two PDFs of one invoice?** No. Only failed files are queued, the worker stops when the file exists, and a unique key on document and kind is the last guard.

**Why a second table and not a status column on the files table?**
- The files table is evidence: insert-only, with a hash for each archived file. A row that starts as "pending" and changes later would weaken that, and its hash and path would have to allow null.

**What if the worker crashes while it records the failure?**
- The failure is written before the message leaves the queue. If the write fails, the message comes back and the worker records it again. The other order could leave a file "pending" for good with nothing working on it.

**What is special about a Japanese credit note?**
- It is a return invoice, 適格返還請求書. The tax agency wants two dates on it: the day of the return and the day of the original sale. Voiding copied the original's date, so the document stated the wrong day of return.
- Its tax rate is the original's. Food goes from 8% to 1% in April 2027; food sold before and returned after is still credited at 8%. A check against the date of the return would refuse the correct rate.

**How do you deploy a change that needs a new table?**
- The migration only adds things, so the running version keeps working when it is pushed first. Then the code is deployed. `/readyz` answers `503` if the order was wrong.
- For the minutes in between, the old version issues documents without a job row. The new code allows for that: a missing row is created when a render fails.
