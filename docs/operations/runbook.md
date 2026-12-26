# Runbook

What to do when something has to be changed or is broken in production. The reasons are in [ADR 0027](../adr/0027-operations.md).

| Part | Where |
|---|---|
| API | Vercel project `jade-invoicing-api`, https://jade-invoicing-api.vercel.app |
| Demo page | Vercel project `jade-invoicing`, https://jade-invoicing.vercel.app |
| Database, files, Vault | Supabase project, Free plan, Frankfurt |
| Alerts | GitHub Actions: `Status` and `Keep-alive`, both twice a day. A failed run sends an email |

**Conventions.** Commands run in Git Bash from the root of the repository. `psql` and `pg_dump` take the connection from `PGHOST`, `PGPORT`, `PGUSER`, `PGPASSWORD`, and `PGDATABASE`, so that no password is in a command. Use the user `postgres` and the session pooler (port 5432). A secret goes through `stdin`, never into a command line. New variables on Vercel only apply to new deployments.

## The status check failed

Open the failed run in GitHub Actions. It shows each check with its value and limit.

| Check | What it means | What to do |
|---|---|---|
| `database_bytes` | More than 400 MB of 500 MB | [The database is filling up](#the-database-is-filling-up) |
| `storage_bytes` | More than 800 MB of 1 GB of files | Lower `RUNS_PER_DAY` in `apps/demo/lib/limits-public.ts`. Issued documents cannot be deleted before their retention ends |
| `queue_age_seconds` | A job has waited for more than 15 minutes | [The worker does not work](#the-worker-does-not-work) |
| `failed_files` | A document has no PDF or XML after 5 attempts | [A file failed](#a-file-failed) |
| `dead_deliveries` | Webhooks were given up, and none arrived for a day | [No webhook arrives](#no-webhook-arrives) |
| `failing_jobs` | The last run of a `pg_cron` job failed | [A scheduled job fails](#a-scheduled-job-fails) |
| A Vercel allowance | More than half of the last 30 days is used | [Somebody uses up the calls](#somebody-uses-up-the-calls) |

A `401` means that the two copies of the status token differ: see [the table of secrets](#replace-a-secret). A `500` means that the API cannot ask the database. The keep-alive then usually fails too; look at the logs, and whether the Supabase project is paused.

**Logs.** `cd apps/api && vercel logs`. The Hobby plan keeps them for [one hour][logs], so look soon. Every answer has a `Request-Id`, which is in the log too.

### The database is filling up

```sql
select oid::regclass, pg_size_pretty(pg_total_relation_size(oid))
from pg_class where relkind = 'r' order by pg_total_relation_size(oid) desc limit 15;
```

These can go at any time, because nothing reads them again:

```sql
truncate pgmq.a_render_pdf, pgmq.a_write_xrechnung, pgmq.a_webhook_deliveries;
```

Above 500 MB, Supabase informs the owner, and after a grace period the project answers `402` ([billing FAQ][billing]).

### The worker does not work

`pg_cron` calls the API every 10 seconds while a job is waiting.

1. Does the database call at all? `select status, return_message from cron.job_run_details order by runid desc limit 5;`
2. What does it get? `select status_code, error_msg, created from net._http_response order by id desc limit 5;` A `401` means that the drain token in Vault differs from the one on Vercel.
3. Are both entries there? `select name from vault.secrets;` must show `drain_url` and `drain_token`.
4. If the calls answer `200` and the jobs still wait, look in the log for `queue message given up` and for `render_pdf`.

Nothing is lost meanwhile. The jobs stay in the queue.

### A file failed

The cause is in the log line `queue message given up`. Fix it first, then:

```bash
cd apps/api
DATABASE_URL=... go run ./cmd/admin requeue-files -invoice <document ID>   # or -all
```

It is safe to repeat.

### No webhook arrives

```sql
select a.started_at, a.response_status, a.error, d.endpoint_id
from app.webhook_attempts a join app.webhook_deliveries d on d.id = a.delivery_id
order by a.started_at desc limit 20;
```

- **`error` is the same for every endpoint:** the cause is on our side. Check `JADE_WEBHOOK_KEYS`, and the log for `webhook secret`.
- **Only one endpoint exists, and it answers an error:** the receiver is at fault. For the demo, that is the demo page.

Then repeat a delivery with `POST /v1/webhook-deliveries/{id}/redeliver`, with a key of that tenant.

### A scheduled job fails

```sql
select j.jobname, r.status, r.return_message, r.end_time
from cron.job_run_details r join cron.job j using (jobid)
where r.status = 'failed' order by r.runid desc limit 10;
```

The check is green again after the job's next good run. For a daily job that can take a day.

### Somebody uses up the calls

```bash
cd apps/api      # and again in apps/demo
vercel firewall traffic list                 # the busiest addresses
vercel firewall ip-blocks block <address>
vercel firewall publish
```

Both projects share the allowance. When it is used up, Vercel stops both for [up to 30 days][hobby], and only a paid plan ends that earlier.

## Deploy

A merge into `main` deploys both projects. The order matters:

1. **Migrations first:** `supabase db push`, before the merge. A migration only adds things, so the code that is running keeps working (ADR 0018).
2. **New variables second,** also before the merge.
3. Merge. CI must be green.
4. `curl https://jade-invoicing-api.vercel.app/readyz` answers `200`. A `503` right after a deployment means that a migration is missing; the log names it.

## Roll back

```bash
cd apps/api      # or apps/demo
vercel rollback <deployment URL>
```

- The Hobby plan goes back **one deployment only** ([Instant Rollback][rollback]). For an older version, revert the commit and merge.
- After a rollback, new merges no longer go live. `vercel promote <deployment URL>` ends that state.
- A rollback restores the old variables too, because they are part of a deployment. Do not roll back past a replaced secret.
- Migrations stay. A wrong one gets a new migration that corrects it.

## Replace a secret

Do this when a secret may have leaked, or when a person who knew it leaves. Set a variable on Vercel like this, and redeploy:

```bash
cd apps/api
vercel env add <NAME> production --sensitive --force     # asks for the value
vercel redeploy https://jade-invoicing-api.vercel.app --environment production
```

| Secret | Steps | Meanwhile |
|---|---|---|
| **Password of `jade_api`** (`JADE_API_DATABASE_URL`) | 1. Set the variable with the new password. 2. `\password jade_api` in `psql`. 3. Redeploy at once | The API fails between 2 and 3, about a minute |
| **Drain token** (`JADE_DRAIN_TOKEN`) | 1. Delete the line `JADE_DRAIN_TOKEN` from `.env.local`. 2. Run `bash scripts/setup-pdf-production.sh`: it makes a new token, writes it to Vercel and Vault, and redeploys | Files and webhooks wait |
| **Key for file storage** (`JADE_S3_ACCESS_KEY_ID`, `JADE_S3_SECRET_ACCESS_KEY`) | 1. Create a second key: Supabase, Storage, S3. 2. Set both variables, redeploy. 3. Delete the old key | Download links from before step 3 stop working. They live for 5 minutes anyway |
| **Key for webhook secrets** (`JADE_WEBHOOK_KEYS`) | [See below](#the-key-that-encrypts-webhook-secrets) | Nothing |
| **Status token** (`JADE_STATUS_TOKEN`) | The commands [below](#once-for-this-slice), with `--force`, then redeploy | The status check fails |
| **Vercel token** (GitHub secret `VERCEL_USAGE_TOKEN`) | Delete it on Vercel, create a new one, `gh secret set VERCEL_USAGE_TOKEN` | A warning in the status check |
| **Password of `postgres`** | Supabase, Database, Settings. Only `cmd/admin` and migrations use it | Nothing |
| **API key of a tenant** | The tenant creates a new one with the API and revokes the old one. A tenant without a working key: `cmd/admin create-key` | Nothing |
| **API keys of the demo** (`JADE_DEMO_DE_KEY`, `JADE_DEMO_JP_KEY`) | The same, then set the variable in `apps/demo` and redeploy, then revoke the old key | Nothing |
| **Signing secret of a webhook** | `POST /v1/webhook-endpoints/{id}/rotate-secret`. For 24 hours both secrets sign | Nothing |

### The key that encrypts webhook secrets

1. Make a key with a new name: `echo "k2:$(openssl rand -base64 32)"`.
2. Put it in front: `JADE_WEBHOOK_KEYS=k2:...,k1:...`. Redeploy. New secrets use it, and old ones still open.
3. Encrypt the old ones again:

   ```bash
   cd apps/api
   DATABASE_URL=... JADE_WEBHOOK_KEYS=k2:...,k1:... go run ./cmd/admin reencrypt-webhook-secrets
   ```

4. Remove `k1` from the variable. Redeploy.

Never do step 3 before step 2: the running API could not open the secrets.

**After a leak** of the key together with the database, the signing secrets themselves are known. Then every tenant also has to rotate them.

## Back up and restore

**There are no backups.** Supabase makes none on the Free plan ([backups][backups]). If the database is lost, everything in it is lost. That is accepted because all data is invented and can be created again (ADR 0027, O7).

A dump by hand, for example before a risky change:

```bash
pg_dump --data-only --no-owner --no-privileges -t 'app.*' -t 'pgmq.q_*' \
  --exclude-table-data=app.tax_rates -f dump.sql
```

It contains names and addresses, so keep it out of the repository and delete it after use. `app.tax_rates` comes from the migrations.

To restore into a new project:

1. `supabase db push`.
2. Load the dump. `replica` switches the triggers off, which would otherwise refuse issued documents. The last two commands ask for all files again, because a dump has none:

   ```bash
   psql --single-transaction -v ON_ERROR_STOP=1 \
     -c 'set session_replication_role = replica' -f dump.sql \
     -c "insert into app.invoice_file_jobs (tenant_id, invoice_id, kind, status)
         select tenant_id, invoice_id, kind, 'failed' from app.invoice_files" \
     -c 'delete from app.invoice_files'
   ```

3. Set the password of `jade_api`, create a key for file storage, and set the variables on Vercel.
4. Run `scripts/setup-pdf-production.sh`, so that the worker is called.
5. `DATABASE_URL=... go run ./cmd/admin requeue-files -all` makes every PDF and XML again.
6. **Erase again what was erased after the dump.** The dump still has those customers. If the old database can be read:

   ```sql
   select tenant_id, action, subject_id, occurred_at from app.audit_log
   where action in ('customer.erase', 'invoice.erase') and occurred_at > '<time of the dump>';
   ```

   If it cannot, tell each tenant the time of the dump. They have to repeat their erasures.

This was carried out on 2026-12-27 with two local databases. All 22 tables were equal, and the 12 files that were made again had the same SHA-256. It has not been done with a Supabase project.

## The demo

- **A customer `demo-*` or an endpoint is missing** (for example after an erasure): run `bash scripts/setup-demo-production.sh`. It creates what is missing. Runs of an erased customer then answer "not found".
- **Too many runs:** the limits are in `apps/demo/lib/limits-public.ts`.

## When the work on this project ends

GitHub switches scheduled workflows off after [60 days without activity][gh-schedule], without an alert from us. Then nobody watches the quotas, and Supabase pauses the project a week later. Push a commit or switch both workflows on again every two months. Otherwise, delete the two Vercel projects, so that nobody finds a broken demo.

## Once for this slice

Before the merge:

```bash
supabase db push          # 20261227090000 and 20261227100000

token=$(openssl rand -hex 32)
printf '%s' "$token" | (cd apps/api && vercel env add JADE_STATUS_TOKEN production --sensitive)
printf '%s' "$token" | gh secret set JADE_STATUS_TOKEN
unset token
```

The firewall rules (ADR 0027, O5). `publish` shows the change and asks; newer versions of the CLI want a person to answer:

```bash
(cd apps/api
  vercel firewall rules add api-requests-per-address --condition '{"type":"path","op":"pre","value":"/"}' \
    --action rate_limit --rate-limit-window 600 --rate-limit-requests 1200 --rate-limit-keys ip
  vercel firewall publish)
(cd apps/demo
  vercel firewall rules update demo-requests-per-visitor --condition '{"type":"path","op":"pre","value":"/_next/","neg":true}' \
    --action rate_limit --rate-limit-window 600 --rate-limit-requests 200 --rate-limit-keys ip
  vercel firewall publish)
```

Only if the owner wants the Vercel allowances to be watched: create a token at https://vercel.com/account/tokens, limited to the team, with an end date. It can also deploy, so read ADR 0027, O4 first. Then `gh secret set VERCEL_USAGE_TOKEN`.

After the merge: `gh workflow run status.yml`, and look at the run.

[logs]: https://vercel.com/docs/logs/runtime
[billing]: https://supabase.com/docs/guides/platform/billing-faq
[hobby]: https://vercel.com/docs/plans/hobby
[rollback]: https://vercel.com/docs/instant-rollback
[backups]: https://supabase.com/docs/guides/platform/backups
[gh-schedule]: https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#schedule
