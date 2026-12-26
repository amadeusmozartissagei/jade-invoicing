# 0027. Watch the free quotas and the worker with one scheduled workflow, and restore from rows instead of backups

- **Status:** Accepted
- **Date:** 2026-12-27
- **Decided by:** The AI coding agent, under the roadmap Hamza Pratama delegated on 2026-12-26; for his later review. O4 needs a token that only he can create.

## Context

The API and the demo run in production on free plans, and nobody watches them. Four things can go wrong without a sound:

- **A quota fills up.** Vercel then stops a feature for up to 30 days ([Hobby plan][hobby]). Supabase answers `402` after a grace period ([billing FAQ][sb-billing]).
- **The worker stops.** Invoices are still issued, but their files and webhooks never come.
- **A secret leaks,** and nobody knows the steps to replace it. For the key that encrypts webhook secrets there was no way at all.
- **The database is lost.** Supabase Free has no backups; their documentation tells free projects to export their data themselves ([backups][sb-backups]).

What can be measured for free, checked on 2026-12-26 and 2026-12-27:

| Limit (ADR 0001) | Where the number comes from |
|---|---|
| Database, 500 MB | `pg_database_size`. Supabase counts the average of the day for the whole organization ([database size][sb-size]) |
| File storage, 1 GB | The sizes in `storage.objects` |
| Vercel: 1,000,000 calls, 4 hours of CPU, 360 GB-hours of memory | `vercel billing usage --json`: the last 30 days as a percentage of the plan ([CLI][vercel-usage]) |
| Supabase egress, 5 GB | Only in the dashboard. Not measured here |

## Decisions

### O1. `GET /internal/status`, with a token of its own

One function in the database, `app.operations_status()`, returns six numbers. The API compares them with limits and answers `200`, or `503` when one is over its limit. The function runs with the rights of its owner, because it counts across all tenants, and it returns nothing but these numbers.

The drain already has a token. The status gets another one, because the caller is GitHub: a token that leaks from there must not be able to start the worker.

**Rejected:** a connection from GitHub to the database (a far stronger secret in more hands), and adding the numbers to the public `/readyz`.

### O2. Six numbers and their limits

| Check | Limit | Why this limit |
|---|---|---|
| `database_bytes` | 400 MB | 80%. At full use every day the demo adds 0.63 MB (ADR 0023, D4), so 158 days are left |
| `storage_bytes` | 800 MB | 80%. The demo adds at most 2.2 MB a day, so 90 days are left |
| `queue_age_seconds` | 15 minutes | The worker looks every 10 seconds. A message that waits for its next try does not count |
| `failed_files` | 0 | Each one is a document without its PDF or XML, until somebody acts (ADR 0019) |
| `dead_deliveries` | 0 | Given up in the last day **while no other delivery arrived**. If others arrive, that one receiver is at fault |
| `failing_jobs` | 0 | `pg_cron` jobs whose last run failed |

A number without a limit, or a limit without a number, is an error. So a check cannot disappear unnoticed.

### O3. A GitHub workflow that fails

`.github/workflows/status.yml` asks twice a day. When it fails, GitHub sends an email to the person who last changed its schedule ([notifications][gh-notif]). That costs nothing and needs no new service. It is separate from the keep-alive, so that a full quota does not look like an API that is down.

Anybody can read the numbers in the log, because the repository is public. They say nothing about a tenant.

### O4. Vercel's allowances through its own CLI, at 50%

The workflow compares the last 30 days with the plan and fails when any allowance is half used. O5 shows why 80% would be too late.

The price is the token. Vercel has no token that can only read, and one that is limited to a project cannot read the usage of the team ([access tokens][vercel-tokens]). So this token could also deploy. Therefore:

- It is **optional**, and the owner decides. Without it the job passes with a warning.
- It is made with an end date, and only for the team.
- The CLI is installed at a fixed version, without install scripts, and before the token is in the environment. The job checks out no code.

Vercel also sends emails about usage by itself. Its documentation does not say at which percentage ([notifications][vercel-notif]). That is what is left without the token.

### O5. Firewall rules that leave time to react

Two findings of the threat model:

- **The API had no limit at all.** One address with 100 requests a second would use up the month's calls, which both projects share, in less than three hours.
- **ADR 0023 calculated wrongly.** It says that one address needs 17 days at the demo's limit. That counts only the calls to the demo. For each of them the demo's server calls the API too: four times for a finished run, and up to nine times for a visitor without a free slot. At 400 requests in 10 minutes, that is **1.7 days**.

Hobby includes one rate limit for each project ([rate limiting][waf]). It answers `429` before any function runs. The limits, for each address in 10 minutes:

| Project | Limit | A million calls take one address |
|---|---|---|
| Demo | 200, was 400. The longest run needs about 20 | 3.5 days |
| API | 1,200, new | 5.8 days |
| Both at once | | 2.2 days |

In the worst case half is used after 26 hours. With a check every 12 hours, at least 14 hours are left to block the address. The commands are in the [runbook](../operations/runbook.md#once-for-this-slice).

The API's limit is higher because all visitors of the demo reach it from the addresses of the demo's server. The database's own calls to the worker are at most 60 in 10 minutes.

**Rejected:** limits per API key in Go. They need shared state, and every refused request would still cost a call.

**Accepted:** many addresses at once can still use up the month. Vercel's own protection against such attacks is part of every plan ([DDoS mitigation][ddos]), but it does not promise to stop a slow one. The demo and the API would then stop until the 30 days are over.

### O6. `cmd/admin reencrypt-webhook-secrets`

It encrypts every webhook secret with the first key of `JADE_WEBHOOK_KEYS`, in one transaction, and then the old key can go. A previous secret that has expired is deleted: it signs nothing any more, and would keep the old key alive. The command prints a count and never a secret. Each changed endpoint gets an audit entry with the ID of the key.

### O7. No automatic backup

Everything in production is invented, and scripts create it again. An automatic dump would cost more than it protects:

- Files that a workflow stores in a public repository can be downloaded by others. So it would have to be encrypted, with one more key that can be lost.
- A dump keeps the data of customers who were erased (ADR 0026). It would need its own retention period.

Instead there is a procedure for a dump by hand and for a restore, in the runbook. It was carried out once on local databases:

- 22 tables had the same content afterwards, by count and by hash.
- The files were not in the dump. They were made again from the rows, and all 12 had **the same SHA-256** as before, because rendering is deterministic (ADR 0017).

**With real tenants this decision is wrong.** Losing invoices that the law tells a tenant to keep is not acceptable. The first step would be the Pro plan with its daily backups, and a copy of the files elsewhere.

### O8. The load test is a Go program in the repository

`apps/api/internal/loadtest` starts the API in its own process and accepts only a database on the same machine. A k6 script needs a URL, and one wrong URL would hit production. It adds no dependency. The tests and the demo server now refuse other machines too.

It can add the time of the network to each statement. Results are in [load-test.md](../operations/load-test.md). In short: one server answers about 140 reads a second, and one number series can issue about 20 invoices a second. Both are far above what the free plan allows in a month, so nothing was changed.

### O9. A threat model whose claims are tested

[threat-model.md](../security/threat-model.md) names a test for each control. `TestThreatModelNamesRealTests` fails when one of them no longer exists.

### O10. Two smaller gaps

- **CI runs once a week** as well. It already fails on known vulnerabilities, but ran only when somebody pushed.
- **The history of `pg_cron` is deleted after three days.** It grew by 8,640 rows a day. This closes a follow-up of ADR 0003.

### Dependencies

`vercel` 69.10.0 (Apache-2.0), only in the workflow. `jq` and `curl` are part of GitHub's runners.

## Acceptance criteria

1. `/internal/status` answers only to its own token. The drain token does not open it, its token does not start the drain, and without a configured token nobody gets in.
2. `app.operations_status()` returns the six numbers. Waiting messages, old dead deliveries, and jobs that work again do not count.
3. A value over its limit gives `503`, one at the limit `200`. A missing or unknown number gives `500`.
4. Runs of `pg_cron` older than three days are deleted, newer ones stay.
5. The workflow fails when the API reports a problem, when a Vercel allowance is half used, and when none is listed. Without the Vercel token it passes with a warning.
6. After `reencrypt-webhook-secrets` every secret opens with the new key alone. If one does not open with the given keys, nothing changes. A second run changes nothing.
7. Every test that the threat model names exists.
8. The load test refuses a database on another machine.
9. The runbook has the steps for each secret, for each check of the status, and for a restore.

## Consequences

**Positive**

- A full quota or a dead worker leads to an email within half a day.
- Each secret can be replaced without losing data.

**Negative, and how we handle it**

- **Half a day is long.** An invoice issued just after a check can miss its file for that time before anybody hears of it. For invented invoices that is enough.
- **GitHub stops scheduled workflows** after 60 days without activity in the repository, this one and the keep-alive together (ADR 0013). Nothing reports that. The runbook has a reminder.
- **Egress is not measured.** 5 GB are about 100,000 downloads of a PDF.
- **The firewall rule counts requests, not tenants.** A tenant behind one address that sends more than two requests a second for ten minutes gets a `429` without a problem body.
- **Nobody measured how much CPU a call needs on Vercel.** The 4 hours of CPU may be used up before the million calls. The workflow watches both.

**How it was checked**

- 48 mutations: 28 in the status, 13 in the new command, 7 in the load test and its guard. Four did not compile at first and were rewritten. Eight passed at first: seven led to better tests, and one showed a condition that did nothing, which was removed.
- The filter of the Vercel job was run by hand on five made-up answers, and the changed stage of `setup-demo-production.sh` with a stand-in for the CLI. **Not checked:** the workflow itself and the firewall rules. Both need production.

## Follow-ups

- Run the workflow once by hand after the first deployment.
- When a real tenant arrives: backups (O7), and limits for each key.

[hobby]: https://vercel.com/docs/plans/hobby
[vercel-usage]: https://vercel.com/docs/cli/usage
[vercel-tokens]: https://vercel.com/docs/accounts/access-tokens
[vercel-notif]: https://vercel.com/docs/notifications
[ddos]: https://vercel.com/docs/vercel-firewall/ddos-mitigation
[waf]: https://vercel.com/docs/vercel-firewall/vercel-waf/rate-limiting
[sb-billing]: https://supabase.com/docs/guides/platform/billing-faq
[sb-backups]: https://supabase.com/docs/guides/platform/backups
[sb-size]: https://supabase.com/docs/guides/platform/database-size
[gh-notif]: https://docs.github.com/en/actions/concepts/workflows-and-actions/notifications-for-workflow-runs
