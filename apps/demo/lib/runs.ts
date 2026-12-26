import "server-only"
import { ApiUnavailable, call, read, type Exchange, type Schemas } from "./api.ts"
import { slotsOf } from "./limits.ts"
import { parseRunId, recorded, type Delivery, type DocumentName, type EventType, type Invoice, type Run, type RunFile } from "./run.ts"
import { draftOf, scenarios, type Country, type Scenario } from "./scenarios.ts"
import { keep, recall } from "./store.ts"
import type { Hook } from "./webhooks.ts"

type FileList = { data: Schemas["InvoiceFile"][]; statuses: Schemas["InvoiceFileState"][] }
type Step = "draft" | "issue" | "void" | "log"

/** After this time an event that nobody remembers is not on its way any more. */
const forgottenAfter = 24 * 3_600_000

export const hookKey = (invoiceId: string, type: string) => `hook/${invoiceId}/${type}`
const stepKey = (invoiceId: string, step: Step) => `step/${invoiceId}/${step}`

/**
 * Starts a run, or returns null when this visitor has no free slot today.
 * A slot is free when its key makes a new draft (lib/limits.ts).
 */
export async function startRun(s: Scenario, visitor: string, now: Date): Promise<string | null> {
  const body = draftOf(s, await buyerId(s), now)
  for (const idempotencyKey of slotsOf(visitor, now)) {
    const x = await call<Invoice & { code?: string }>(s.country, "POST", "/v1/invoices", { body, idempotencyKey })
    const { code } = x.body
    if (x.responseHeaders["idempotent-replayed"] || code === "idempotency_key_reused" || code === "idempotency_key_in_use") continue
    if (x.status !== 201) throw new ApiUnavailable(`POST /v1/invoices: status ${x.status}, ${code}`)
    await keep(stepKey(x.body.id, "draft"), x)
    return `${s.country}-${x.body.id}`
  }
  return null
}

/**
 * Issues or voids. The API decides whether the invoice is in the right state.
 * Repeating a step is harmless: the key belongs to the invoice, so the API
 * answers with the first response, and after a day it refuses.
 */
export async function advance(id: string, step: "issue" | "void"): Promise<Run | "refused" | null> {
  const found = await findInvoice(id)
  if (!found) return null
  const { scenario, invoice } = found
  if (step === "void" && !scenario.voidReason) return null
  const x = await call<unknown>(scenario.country, "POST", `/v1/invoices/${invoice.body.id}/${step}`, {
    idempotencyKey: `demo-${step}-${invoice.body.id}`,
    body: step === "void" ? { reason: scenario.voidReason } : undefined,
  })
  if (x.status === 200 && !x.responseHeaders["idempotent-replayed"]) await keep(stepKey(invoice.body.id, step), x)
  if (x.status >= 500) throw new ApiUnavailable(`${step}: status ${x.status}`)
  return x.status === 200 ? loadRun(id) : "refused"
}

/** Reads the state of a run from the API. Null when there is no such run. */
export async function loadRun(id: string): Promise<Run | null> {
  const found = await findInvoice(id)
  if (!found) return null
  const { scenario, invoice: x } = found
  const { country } = scenario
  const invoice = x.body
  const issued = invoice.status !== "draft"
  const creditNote = invoice.voided_at ? await creditNoteOf(country, invoice) : null

  const [draft, issue, voided, invoiceFiles, creditNoteFiles, issuedEvent, voidedEvent, creditedEvent] = await Promise.all([
    recall<Exchange>(stepKey(invoice.id, "draft")),
    issued ? recall<Exchange>(stepKey(invoice.id, "issue")) : null,
    creditNote ? recall<Exchange>(stepKey(invoice.id, "void")) : null,
    issued ? read<FileList>(country, `/v1/invoices/${invoice.id}/files`) : null,
    creditNote ? read<FileList>(country, `/v1/invoices/${creditNote.id}/files`) : null,
    issued ? recall<Hook>(hookKey(invoice.id, "invoice.issued")) : null,
    creditNote ? recall<Hook>(hookKey(invoice.id, "invoice.voided")) : null,
    creditNote ? recall<Hook>(hookKey(creditNote.id, "credit_note.issued")) : null,
  ])

  const events = [
    ...(issued ? [{ type: "invoice.issued" as const, at: invoice.issued_at!, hook: issuedEvent }] : []),
    ...(creditNote
      ? [
          { type: "invoice.voided" as const, at: invoice.voided_at!, hook: voidedEvent },
          { type: "credit_note.issued" as const, at: invoice.voided_at!, hook: creditedEvent },
        ]
      : []),
  ]
  const log = issued ? await logOf(country, invoice.id, events) : null

  const run: Run = {
    id,
    scenario: scenario.id,
    invoice,
    creditNote,
    // The original answer, or what the API says about the document now.
    exchanges: {
      draft: draft ?? x,
      issue: issue ?? (issued ? x : undefined),
      void: voided ?? (creditNote ? x : undefined),
      files: (creditNoteFiles && withoutUrls(creditNoteFiles)) ?? (invoiceFiles ? withoutUrls(invoiceFiles) : undefined),
      log: log?.exchange,
    },
    files: [...filesOf("invoice", invoiceFiles), ...filesOf("credit-note", creditNoteFiles)],
    events: events.map(({ type, at, hook }) => {
      const delivery = log?.exchange.body.data.find((d) => d.event_type === type) ?? null
      return { type, hook, delivery, forgotten: !hook && !delivery && Date.now() - Date.parse(at) > forgottenAfter }
    }),
    complete: false,
  }
  run.complete =
    invoice.status === (scenario.voidReason ? "voided" : "issued") && run.files.every((f) => f.status === "ready") && run.events.every(recorded)
  if (run.complete && log?.fresh) await keep(stepKey(invoice.id, "log"), log.exchange)
  return run
}

/** The newest run of a scenario that went through all its steps. */
export async function latestFinished(s: Scenario): Promise<string | null> {
  const status = s.voidReason ? "voided" : "issued"
  const list = await read<{ data: Invoice[] }>(s.country, `/v1/invoices?customer_id=${await buyerId(s)}&document_type=invoice&status=${status}&limit=3`)
  for (const invoice of list.body.data) {
    const id = `${s.country}-${invoice.id}`
    if ((await loadRun(id))?.complete) return id
  }
  return null
}

/** Fetches a file of a run from the storage. The signed URL stays here. */
export async function openFile(id: string, document: DocumentName, kind: string): Promise<{ name: string; type: string; body: ArrayBuffer } | null> {
  const found = await findInvoice(id)
  if (!found) return null
  const { country } = found.scenario
  const doc = document === "invoice" ? found.invoice.body : await creditNoteOf(country, found.invoice.body)
  if (!doc) return null
  const files = await read<FileList>(country, `/v1/invoices/${doc.id}/files`)
  const file = files.body.data.find((f) => f.kind === kind)
  if (!file) return null
  let body: ArrayBuffer
  try {
    const response = await fetch(file.url, { cache: "no-store", signal: AbortSignal.timeout(12_000) })
    if (!response.ok) throw new Error(`status ${response.status}`)
    body = await response.arrayBuffer()
  } catch {
    // Not the cause: it can name the signed URL.
    throw new ApiUnavailable("the storage did not give the file")
  }
  return { name: `${doc.number}.${kind === "pdf" ? "pdf" : "xml"}`, type: file.content_type, body }
}

/**
 * The invoice of a run. Any other document of the tenant is not one: a run's
 * buyer is the buyer of a scenario.
 */
async function findInvoice(id: string): Promise<{ scenario: Scenario; invoice: Exchange<Invoice> } | null> {
  const parsed = parseRunId(id)
  if (!parsed) return null
  const { country, invoiceId } = parsed
  const x = await call<Invoice>(country, "GET", `/v1/invoices/${invoiceId}`)
  if (x.status === 404) return null
  if (x.status !== 200) throw new ApiUnavailable(`GET invoice: status ${x.status}`)
  if (x.body.document_type !== "invoice") return null
  for (const scenario of Object.values(scenarios)) {
    if (scenario.country === country && (await buyerId(scenario)) === x.body.customer_id) return { scenario, invoice: x }
  }
  return null
}

/**
 * The credit note of a void. Both are written in one transaction, so it was
 * created at the moment the invoice was voided.
 */
async function creditNoteOf(country: Country, invoice: Invoice): Promise<Invoice | null> {
  if (!invoice.voided_at) return null
  const until = new Date(Date.parse(invoice.voided_at) + 1000).toISOString()
  const query = new URLSearchParams({
    document_type: "credit_note",
    customer_id: invoice.customer_id,
    created_after: invoice.voided_at,
    created_before: until,
  })
  const list = await read<{ data: Invoice[] }>(country, `/v1/invoices?${query}`)
  return list.body.data.find((d) => d.preceding_invoice_id === invoice.id) ?? null
}

type Log = Exchange<{ data: Delivery[]; next_cursor: string | null }>

/**
 * The API's record of a run's deliveries. The log names the event and not the
 * invoice, but a delivery is written in the transaction that issues or voids,
 * so it has the same time to the microsecond.
 */
async function logOf(country: Country, invoiceId: string, events: { type: EventType; at: string }[]): Promise<{ exchange: Log; fresh: boolean } | null> {
  const kept = await recall<Log>(stepKey(invoiceId, "log"))
  if (kept) return { exchange: kept, fresh: false }
  const endpoint = await endpointId(country)
  if (!endpoint) return null
  const x: Log = await read(country, `/v1/webhook-endpoints/${endpoint}/deliveries?limit=100`)
  // The page shows this run's entries, not everybody's.
  const data = x.body.data.filter((d) => events.some((e) => e.type === d.event_type && e.at === d.created_at))
  return { exchange: { ...x, body: { ...x.body, data } }, fresh: true }
}

function filesOf(document: DocumentName, x: Exchange<FileList> | null): RunFile[] {
  return (x?.body.statuses ?? []).flatMap(({ kind, status }) => {
    if (kind !== "pdf" && kind !== "xrechnung") return []
    const file = x?.body.data.find((f) => f.kind === kind)
    return [{ document, kind, status, size: file?.byte_size, sha256: file?.sha256 }]
  })
}

/** Whoever has a signed URL can read the file, so the page does not show it. */
function withoutUrls(x: Exchange<FileList>): Exchange<FileList> {
  return { ...x, body: { ...x.body, data: x.body.data.map((f) => ({ ...f, url: `${new URL(f.url).origin}/…` })) } }
}

// IDs that never change once the tenants are set up (scripts/seed.ts).
const ids = new Map<string, string>()

async function buyerId(s: Scenario): Promise<string> {
  const known = ids.get(s.id)
  if (known) return known
  const list = await read<{ data: Schemas["Customer"][] }>(s.country, `/v1/customers?external_ref=${s.buyer.external_ref}`)
  const id = list.body.data[0]?.id
  if (!id) throw new ApiUnavailable(`the tenant has no customer ${s.buyer.external_ref}; run scripts/seed.ts`)
  ids.set(s.id, id)
  return id
}

async function endpointId(country: Country): Promise<string | null> {
  const known = ids.get(country)
  if (known) return known
  const list = await read<{ data: Schemas["WebhookEndpoint"][] }>(country, "/v1/webhook-endpoints")
  const id = list.body.data.find((e) => e.url.endsWith(`/api/webhooks/${country}`))?.id
  if (id) ids.set(country, id)
  return id ?? null
}
