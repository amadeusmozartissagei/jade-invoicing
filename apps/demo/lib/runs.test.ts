import assert from "node:assert/strict"
import { createServer, type IncomingMessage } from "node:http"
import type { AddressInfo } from "node:net"
import { after, beforeEach, test } from "node:test"
import { ApiUnavailable } from "./api.ts"
import { RUNS_PER_VISITOR } from "./limits-public.ts"
import { slotsOf } from "./limits.ts"
import { advance, loadRun, openFile, startRun } from "./runs.ts"
import { scenarios } from "./scenarios.ts"

// A stand-in for the API with just what these rules need. The end-to-end test
// runs against the real one.
const issued = "11111111-1111-4111-8111-111111111111"
const foreign = "22222222-2222-4222-8222-222222222222"
const credit = "33333333-3333-4333-8333-333333333333"
const customerOf = (ref: string) => `customer of ${ref}`
const now = new Date("2026-12-26T12:00:00Z")

let posts: { path: string; key: string }[] = []
let paths: string[] = []
let create: (key: string) => { status: number; body: object; headers?: Record<string, string> }

const document = (id: string, customer: string, type = "invoice") => ({
  id, customer_id: customer, document_type: type, status: "issued", number: "7", issued_at: "2026-12-26T12:00:00Z", voided_at: null, lines: [], tax_breakdown: [],
})
function answer(request: IncomingMessage): { status: number; body: object; headers?: Record<string, string> } {
  const url = new URL(request.url!, "http://api")
  paths.push(url.pathname)
  if (request.method === "POST") {
    const key = String(request.headers["idempotency-key"]).replaceAll('"', "")
    posts.push({ path: url.pathname, key })
    return url.pathname === "/v1/invoices" ? create(key) : { status: 409, body: { code: "invoice_not_draft" } }
  }
  if (url.pathname === "/v1/customers") return { status: 200, body: { data: [{ id: customerOf(url.searchParams.get("external_ref")!) }] } }
  if (url.pathname === `/v1/invoices/${issued}`) return { status: 200, body: document(issued, customerOf("demo-de-rates")) }
  if (url.pathname === `/v1/invoices/${foreign}`) return { status: 200, body: document(foreign, "customer of somebody else") }
  if (url.pathname === `/v1/invoices/${credit}`) return { status: 200, body: document(credit, customerOf("demo-de-rates"), "credit_note") }
  if (url.pathname.endsWith("/files")) {
    const url = "https://storage.example/invoice.pdf?X-Amz-Signature=signed"
    return { status: 200, body: { data: [{ kind: "pdf", byte_size: 1, sha256: "", url }], statuses: [{ kind: "pdf", status: "ready" }] } }
  }
  if (url.pathname === "/v1/webhook-endpoints") return { status: 200, body: { data: [] } }
  return { status: 404, body: { code: "not_found" } }
}
const api = createServer((request, response) => {
  const { status, body, headers } = answer(request)
  response.writeHead(status, { "Content-Type": "application/json", ...headers }).end(JSON.stringify(body))
})
await new Promise<void>((resolve) => api.listen(0, "127.0.0.1", resolve))
process.env.JADE_API_URL = `http://127.0.0.1:${(api.address() as AddressInfo).port}`
process.env.JADE_DEMO_DE_KEY = "the-german-key"
process.env.JADE_DEMO_JP_KEY = "the-japanese-key"
after(() => api.close())
beforeEach(() => {
  posts = []
  paths = []
})

const created = { status: 201, body: document("44444444-4444-4444-8444-444444444444", "") }

test("a run takes the visitor's first free slot", async () => {
  const slots = slotsOf("visitor", now)
  const taken = [
    { status: 201, body: created.body, headers: { "Idempotent-Replayed": "true" } }, // used today for the same invoice
    { status: 422, body: { code: "idempotency_key_reused" } }, // used today for the other one
    { status: 409, body: { code: "idempotency_key_in_use" } }, // used right now
  ]
  create = (key) => taken[slots.indexOf(key)] ?? created
  assert.equal(await startRun(scenarios["de-rates"], "visitor", now), "de-44444444-4444-4444-8444-444444444444")
  assert.deepEqual(posts.map((p) => p.key), slots.slice(0, 4))
})

test("without a free slot nothing is created", async () => {
  create = () => ({ status: 201, body: created.body, headers: { "Idempotent-Replayed": "true" } })
  assert.equal(await startRun(scenarios["jp-return"], "visitor", now), null)
  assert.equal(posts.length, RUNS_PER_VISITOR)
})

test("an API that fails uses up no more slots", async () => {
  create = () => ({ status: 503, body: { code: "unavailable" } })
  await assert.rejects(startRun(scenarios["de-rates"], "visitor", now), ApiUnavailable)
  assert.equal(posts.length, 1)
})

test("the page gets neither the key nor a signed URL", async () => {
  const run = await loadRun(`de-${issued}`)
  assert.equal(run?.scenario, "de-rates")
  assert.equal(run.exchanges.files?.status, 200)
  assert.doesNotMatch(JSON.stringify(run), /the-german-key|Authorization|X-Amz/i)
})

test("documents that are not the invoice of a run do not exist", async () => {
  for (const id of [`de-${foreign}`, `de-${credit}`, `jp-${issued}`]) {
    assert.equal(await loadRun(id), null, id)
    assert.equal(await openFile(id, "invoice", "pdf"), null, id)
    assert.equal(await advance(id, "issue"), null, id)
  }
  assert.deepEqual(posts, [])
})

test("an ID that cannot be a run never reaches the API", async () => {
  for (const id of ["", "de", issued, `fr-${issued}`, `de_${issued}`, `de-${issued}/void`, "de-../customers", `de-${issued.toUpperCase().replaceAll("1", "A")}`]) {
    assert.equal(await loadRun(id), null, id)
  }
  assert.deepEqual(paths, [])
})

test("a step that does not belong to the scenario is never sent", async () => {
  assert.equal(await advance(`de-${issued}`, "void"), null)
  assert.deepEqual(posts, [])
})

test("a step out of order is refused by the API and shown as that", async () => {
  assert.equal(await advance(`de-${issued}`, "issue"), "refused")
})
