# Interview notes: slice 0, baseline

**How do you test database code without Docker?**
- **Locally:** a script creates a native Postgres 17 cluster, installs the real `pgmq` from its SQL file, and applies every migration. Four things that only Supabase has are stand-ins that record calls: `pg_cron`, `pg_net`, Vault, and the Storage table.
- **In CI:** the same tests run on the real Supabase stack. CI decides whether a change ships, so a wrong stand-in cannot let a bug through; it can only waste a push.

**Why not test against a hosted database?**
- The only free project is the live one. Issued invoices cannot be deleted by design, so test data would stay forever. Each query would also take about 260 ms instead of under 1 ms.

**What went wrong with the PDF migration?**
- The code that needed a new queue was deployed, and the migration that creates it was not pushed. `/healthz` was green for a month, because it only says that the process runs.
- **The fix:** the binary knows the newest migration it was built with, and `/readyz` compares it with the database. A scheduled job calls `/readyz` twice a day and sends an email when it fails.
- **Why not block the deployment?** The pipeline would need the production database password. For this project the later alarm is the smaller risk.

**Why must `postgres` not be a superuser in the local database?**
- A superuser skips every permission check. On Supabase the `postgres` role is not one, so a missing grant would pass locally and fail in production.

**What does `govulncheck` add over a dependency scanner?**
- It follows the calls. It reports a vulnerability only if this code reaches the vulnerable function, including in Go's standard library, so a red build is worth reading.
