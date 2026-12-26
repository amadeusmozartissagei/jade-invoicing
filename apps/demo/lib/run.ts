// The state of a run, as the server sends it to the page.
import type { components } from "./openapi.gen.ts"
import type { Exchange } from "./api.ts"
import type { Country, ScenarioId } from "./scenarios.ts"
import type { Hook } from "./webhooks.ts"

type Schemas = components["schemas"]
export type Invoice = Schemas["Invoice"]
export type Delivery = Schemas["WebhookDelivery"]
export type DocumentName = "invoice" | "credit-note"
export type EventType = Schemas["EventType"]

export interface RunFile {
  document: DocumentName
  kind: "pdf" | "xrechnung"
  status: "pending" | "ready" | "failed"
  size?: number
  sha256?: string
}

export interface RunEvent {
  type: EventType
  /** What the receiver got. Null until it arrives, or when it was dropped from the cache. */
  hook: Hook | null
  /** The API's own record of the delivery. */
  delivery: Delivery | null
  /** Both are gone: the run is old. */
  forgotten: boolean
}

export interface Run {
  id: string
  scenario: ScenarioId
  invoice: Invoice
  creditNote: Invoice | null
  exchanges: Partial<Record<"draft" | "issue" | "void" | "files" | "log", Exchange>>
  files: RunFile[]
  events: RunEvent[]
  complete: boolean
}

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/

/** A run is an invoice of one of the two tenants: `de-<invoice ID>`. */
export function parseRunId(id: string): { country: Country; invoiceId: string } | null {
  const country = id.slice(0, 2)
  const invoiceId = id.slice(3)
  if ((country !== "de" && country !== "jp") || id[2] !== "-" || !uuid.test(invoiceId)) return null
  return { country, invoiceId }
}

/** Whether the event reached this site, by any evidence that is left. */
export function arrived(e: RunEvent): boolean {
  return e.hook !== null || e.delivery?.status === "succeeded" || e.forgotten
}

/** Whether the API has recorded that too. Without its record, arrival is all we can know. */
export function recorded(e: RunEvent): boolean {
  return e.delivery ? e.delivery.status === "succeeded" : arrived(e)
}

/** Something is on its way, so it is worth asking the API again. */
export function waiting(run: Run): boolean {
  return run.files.some((f) => f.status === "pending") || run.events.some((e) => !recorded(e) && e.delivery?.status !== "dead")
}
