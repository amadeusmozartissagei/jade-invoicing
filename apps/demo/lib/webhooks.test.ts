import assert from "node:assert/strict"
import { test } from "node:test"
import { Webhook } from "standardwebhooks"
import { verify } from "./webhooks.ts"

const secret = `whsec_${Buffer.from("a secret for this test only 12345").toString("base64")}`
const body = JSON.stringify({ type: "invoice.issued", timestamp: "2026-12-26T12:00:00Z", data: { id: "1" } })

function signed(at = new Date(), by = secret): Headers {
  return new Headers({ "webhook-id": "msg-1", "webhook-timestamp": String(Math.floor(at.getTime() / 1000)), "webhook-signature": new Webhook(by).sign("msg-1", at, body) })
}
const without = (name: string) => {
  const headers = signed()
  headers.delete(name)
  return headers
}
const minutes = (n: number) => new Date(Date.now() + n * 60_000)

test("a signed event is accepted", () => {
  const hook = verify(secret, signed(), body, new Date("2026-12-26T12:00:01Z"))
  assert.equal(hook.id, "msg-1")
  assert.equal(hook.event.type, "invoice.issued")
  assert.equal(hook.receivedAt, "2026-12-26T12:00:01.000Z")
})

for (const [name, headers, text] of [
  ["another body", signed(), body.replace("issued", "voided")],
  ["another secret", signed(new Date(), `whsec_${Buffer.from("some other secret, also not real").toString("base64")}`), body],
  ["a time 6 minutes ago", signed(minutes(-6)), body],
  ["a time in 6 minutes", signed(minutes(6)), body],
  ["no ID", without("webhook-id"), body],
  ["no time", without("webhook-timestamp"), body],
  ["no signature", without("webhook-signature"), body],
] as const) {
  test(`an event with ${name} is refused`, () => {
    assert.throws(() => verify(secret, headers, text, new Date()))
  })
}
