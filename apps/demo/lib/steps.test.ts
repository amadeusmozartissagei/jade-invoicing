import assert from "node:assert/strict"
import { test } from "node:test"
import { waiting, type Run } from "./run.ts"
import { stepsOf } from "./steps.ts"

const delivery = (status: string) => ({ status }) as Run["events"][number]["delivery"]
function run(scenario: Run["scenario"], status: string, rest: Partial<Run> = {}): Run {
  return { id: "", scenario, invoice: { status } as Run["invoice"], creditNote: null, exchanges: {}, files: [], events: [], complete: false, ...rest }
}
const strokes = (r: Run) => stepsOf(r).filter((s) => s.done).map((s) => s.name).join(" ")
const pdf = (status: "pending" | "ready" | "failed", document: "invoice" | "credit-note" = "invoice") => ({ document, kind: "pdf" as const, status })
const event = (status: string, hook = false) => ({ type: "invoice.issued" as const, hook: hook ? ({} as Run["events"][number]["hook"]) : null, delivery: delivery(status), forgotten: false })

test("each step writes one stroke", () => {
  assert.equal(strokes(run("de-rates", "draft")), "draft")
  assert.equal(strokes(run("de-rates", "issued", { files: [pdf("pending")], events: [event("pending")] })), "draft issue")
  assert.equal(strokes(run("de-rates", "issued", { files: [pdf("ready")], events: [event("pending", true)] })), "draft issue files webhook")
  assert.equal(strokes(run("de-rates", "issued", { files: [pdf("ready")], events: [event("succeeded", true)] })), "draft issue files webhook log")
  assert.equal(strokes(run("de-rates", "issued", { files: [pdf("failed")], events: [event("succeeded", true)] })), "draft issue webhook log")
})

test("an invoice that will be voided is not finished before that", () => {
  const issued = run("de-void", "issued", { files: [pdf("ready")], events: [event("succeeded", true)] })
  assert.equal(strokes(issued), "draft issue")
  assert.equal(strokes({ ...issued, creditNote: {} as Run["creditNote"] }), "draft issue void files webhook")
})

test("the page asks again only while something is on its way", () => {
  assert.equal(waiting(run("de-rates", "draft")), false)
  assert.equal(waiting(run("de-rates", "issued", { files: [pdf("pending")], events: [event("succeeded")] })), true)
  assert.equal(waiting(run("de-rates", "issued", { files: [pdf("ready")], events: [event("pending", true)] })), true)
  assert.equal(waiting(run("de-rates", "issued", { files: [pdf("failed")], events: [event("dead")] })), false)
})
