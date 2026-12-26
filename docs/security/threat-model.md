# Threat model

What an attacker could want from this system, what stops them, and what is accepted. Written on 2026-12-27 for the API, the worker, and the demo as they run in production ([ADR 0027](../adr/0027-operations.md), O9).

Every control names the test that proves it, or the file where it is set. `TestThreatModelNamesRealTests` fails when a named test does not exist any more. Tests in quotation marks belong to the demo (`apps/demo`).

This is the work of the same agent that wrote the code. Nobody else has reviewed it, and no penetration test was made.

## What is worth protecting

| Asset | Where |
|---|---|
| Names, addresses, and contacts of customers | `customers`, `invoice_parties`, files, answers kept for 24 hours |
| Issued invoices: complete, unchanged, numbered without gaps | Database and file storage |
| API keys of tenants | Only their SHA-256 is stored |
| Signing secrets of webhooks | Encrypted in the database |
| Secrets of the operator | Vercel, Supabase Vault, GitHub, one laptop |
| The free quotas, because the service stops without them | Vercel, Supabase |

All data in production is invented. The model treats it as if it were real.

## Trust boundaries

```mermaid
flowchart LR
  visitor[Visitor, not trusted] -->|1| demo[Demo on Vercel]
  client[Tenant's server, trusted for its own data] -->|2| api[API on Vercel]
  demo -->|2| api
  api -->|3| db[(Postgres, Vault, queues)]
  api -->|4| files[(File storage)]
  db -->|5: worker call| api
  api -->|6| hook[Receivers of webhooks, not trusted]
  github[GitHub Actions] -->|7: status| api
```

1. Anybody. No account, no input except the choice of one of four invoices.
2. An API key for each tenant.
3. The role `jade_api`, which is under row-level security.
4. A key for the storage. It reaches every file.
5. The drain token.
6. An address that the tenant chose.
7. The status token.

## Threats

### T1. A tenant reads or changes the data of another one

| Control | Proof |
|---|---|
| Row-level security on every table; the tenant is set for each transaction | `TestTenantIsolation`, `TestInTenantTxScopesTenant` |
| Foreign keys include the tenant, so a row cannot refer to another tenant's row | `TestCrossTenantReferences` |
| An ID of another tenant looks like an unknown one | `TestErasingIsPerTenant`, `TestSellerProfileIsPerTenant` |
| Idempotency keys belong to one tenant | `TestKeysArePerTenant` |
| Supabase's own API roles cannot reach the schema | `TestNoAccessForSupabaseAPIRoles` |
| The few functions that see all tenants are a fixed list | `TestFindAPIKey` |

**Accepted:** the queues have no row-level security. Their messages hold only IDs.

### T2. Somebody has a stolen API key

| Control | Proof |
|---|---|
| A key can be revoked at once, also while a request with it is running | `TestRevokeAPIKey`, `TestRevocationDoesNotWaitForARunningRequest` |
| A tenant that has no working key gets one from the operator | `TestTheOperatorCanReplaceTheLastKey` |
| Only a hash is stored. Lists and repeated answers never contain the key | `TestCreateTenant`, `TestCreateAndListAPIKeys`, `TestReplayNeverContainsTheAPIKey` |
| Unknown, expired, and revoked keys get the same answer | `TestRejectedKeysLookTheSame` |
| An issued invoice cannot be changed or deleted, whatever the key does | `TestIssuedInvoiceIsImmutable`, `TestIssuedDocumentsAreKeptUntilTheirRetentionEnds` |
| The audit log names the key of each change and cannot be edited | `TestCustomerChangesAreAudited`, `TestInsertOnlyTables` |

**Accepted:** every key can do everything for its tenant, including exporting and erasing customers. There are no scopes. A key has 256 random bits, so failed attempts are not counted.

### T3. A webhook address leads into a private network (SSRF)

| Control | Proof |
|---|---|
| Only `https` on port 443, and no internal address | `TestCheckURL` |
| The address is checked at the moment of the connection, after DNS | `TestOnlyPublicAddressesAreAllowed`, `TestNameThatChangesItsAddress` |
| Nothing is sent to an internal address, and redirects are not followed | `TestInternalAddressIsNeverContacted`, `TestRedirectIsNotFollowed` |
| The client has no second way to connect, such as a proxy | `TestTransportHasNoWayAroundTheCheck`, `TestDefaultSenderRefusesInternalAddresses` |
| The tenant learns a fixed error text, not what was found there | `TestConnectionErrorsHaveFixedTexts`, `TestDeliveryLeaksNothing` |
| A tenant has at most 5 endpoints, so it cannot flood a victim | `TestWebhookEndpointsPerTenantAreLimited` |

### T4. Somebody forges a webhook or reads its secret

| Control | Proof |
|---|---|
| Every event is signed, with its time | `TestSignatureWithReferenceLibrary` |
| Secrets are encrypted, each for its own endpoint | `TestWebhookSecretIsStoredEncrypted`, `TestSealedSecretOpensOnlyForItsEndpointAndKey` |
| A secret is shown once and is not in repeated answers | `TestReplayNeverContainsTheSecret` |
| The key that encrypts can be replaced | `TestReencryptWebhookSecrets` |
| An event has no personal data, so a wrong receiver learns little | `TestIssueFansOutToWebhookEndpoints` |

### T5. Somebody calls the internal addresses

| Control | Proof |
|---|---|
| The worker and the status each need their own token, compared in constant time | `TestDrainNeedsTheToken`, `TestStatusNeedsItsOwnToken` |
| A stolen drain token only makes the worker look earlier. Messages come from the queue, not from the caller | `TestSurplusMessagesSendNothing` |
| One call ends within 23 seconds, whatever is in the queue | `TestDrainEndsInTime` |

**Accepted:** the numbers of the status check are in a public log of GitHub. They are totals and name no tenant.

### T6. A link to a file leaks

| Control | Proof |
|---|---|
| The bucket is private. A link needs a valid signature | `TestObjectsNeedAValidSignature` |
| A link works for 5 minutes | `downloadTTL` in `apps/api/internal/httpserver/files.go` |
| The demo never gives a link to the browser | `"the page gets neither the key nor a signed URL"` |

**Accepted:** within the 5 minutes, whoever has the link has the file. The storage key opens the files of all tenants, because Supabase has no smaller one. It exists only as a secret on Vercel.

### T7. Somebody uses the service up

| Control | Proof |
|---|---|
| Firewall rules: 200 requests in 10 minutes for each address at the demo, 1,200 at the API | ADR 0027, O5. The API's rule has to be set by hand |
| A malformed key costs no query | `TestMalformedKeysNeverReachTheDatabase` |
| A request is at most 1 MiB | `TestOversizedBodyIsRejected`, `TestBodyWithoutLengthIsCutOff` |
| One tenant cannot block the worker for the others | `TestTenantsTakeTurns`, `TestHangingMessagesLeaveRoomForOtherTenants` |
| The demo makes at most 12 runs a day for each country | `"all visitors of a day share one fixed set of slots"`, `"without a free slot nothing is created"` |
| An alert at half of Vercel's quota and at 80% of Supabase's | `TestStatusLimits`, `.github/workflows/status.yml` |

**Accepted:**

- **One address can use up the month's calls** in 2 to 6 days if nobody reacts to the alert. Many addresses together are faster. The service then stops for up to 30 days.
- **A well-formed key costs one query** even when it is wrong, and so does `/readyz`.
- **A tenant can fill the database.** There are no quotas for tenants. Only the operator creates tenants.

### T8. A visitor of the demo gets more than the demo

| Control | Proof |
|---|---|
| The visitor can choose one of four invoices and send nothing else | `"cannot make the demo do anything but its four runs"` |
| Only documents of these four buyers exist for the page | `"documents that are not the invoice of a run do not exist"` |
| Another website cannot start a run | `"cannot make the demo do anything but its four runs"` |
| A made-up event is refused | `"cannot send an event of their own"`, `"a signed event is accepted"` |
| No secret reaches the browser, and a foreign script does not run | `"finds no secret in what the browser gets, and cannot run a script of their own"` |
| A visitor's address is not stored | `slotsOf` in `apps/demo/lib/limits.ts` |

**Accepted:** three addresses can use up a country's runs of the day; the others then see a finished run. Whoever has the link of a run can issue or void it. The data is invented.

### T9. Text from a customer does something

| Control | Proof |
|---|---|
| Text in a PDF is data and never Typst code | `TestCustomerTextIsLiteral` |
| Text in the XML is escaped by the encoder | `TestEveryTermIsInItsElement`, which has a `&` in a note |
| SQL only gets values as parameters, generated by `sqlc` | `apps/api/internal/store/queries` |
| Unknown fields and characters that cannot be stored are refused | `TestNULIsAClientError`, `TestFieldErrors` |

### T10. Personal data ends up where nobody looks

| Control | Proof |
|---|---|
| Logs and the audit log hold no values | `TestCustomerDataStaysOutOfLogs`, `TestCustomerChangesAreAudited` |
| Erasing searches every table | `TestErasingACustomerLeavesItsDataInIssuedDocumentsOnly` |
| The files that the PDF program reads are deleted after each document | `apps/api/internal/invoicepdf/invoicepdf.go` |

**Accepted:** if a server is stopped in the middle of a PDF, its input stays on that server's disk until Vercel removes the server.

### T11. A dependency or the build is attacked

| Control | Proof |
|---|---|
| Go modules and npm packages have fixed versions and hashes | `go.sum`, `package-lock.json`; `go mod verify` in CI |
| Known vulnerabilities fail CI, also once a week without a change | `.github/workflows/ci.yml` |
| Actions are fixed to a commit, and the workflows can only read the code | `.github/workflows` |
| The PDF program is checked against its hash before it is built in | `apps/api/scripts/fetch-typst.sh` |

**Accepted:** a new version of a dependency is not reviewed line by line. The branch `main` is not protected on GitHub, so a stolen GitHub account can deploy.

### T12. A secret of the operator leaks

| Control | Proof |
|---|---|
| No secret is in the repository. GitHub refuses to accept known kinds | Secret scanning with push protection, switched on for this repository (checked on 2026-12-27) |
| An error in the key for webhook secrets does not show the key | `TestBadKeyringIsRefusedWithoutShowingIt` |
| `jade_api` can only do what the API needs, even with its password | `TestKeysAndSeriesChangeOnlyAsDesigned`, `TestInsertOnlyTables` |
| Each secret has steps for replacing it | [Runbook](../operations/runbook.md#replace-a-secret) |
| Tests and local tools refuse a database on another machine | `TestOnlyALocalDatabase` |

**Accepted:**

- The laptop of the owner has the password of `postgres` in an ignored file. Whoever has that has everything.
- GitHub does not know the format of our API keys, so it would not stop one in a commit.
- The optional Vercel token can also deploy (ADR 0027, O4).

## What was found while writing this

| Finding | What happened |
|---|---|
| The API had no limit at all: a month's calls in under three hours | A firewall rule (O5) |
| The demo's limit was calculated without the calls it causes: 1.7 days instead of 17 | Limit halved, alert twice a day (O5) |
| The key for webhook secrets could never be retired | A command (O6) |
| Known vulnerabilities were noticed only after a push | A weekly run (O10) |
| The demo server and the tests would have accepted the production database | They refuse it now |
| No limit for each tenant, no scopes for keys, no protected branch | Not changed. They matter with the first real tenant |
