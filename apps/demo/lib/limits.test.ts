import assert from "node:assert/strict"
import { test } from "node:test"
import { RUNS_PER_DAY, RUNS_PER_VISITOR } from "./limits-public.ts"
import { slotsOf, visitorOf } from "./limits.ts"

const morning = new Date("2026-12-26T00:00:00Z")
const night = new Date("2026-12-26T23:59:59Z")

test("a visitor has a few slots a day, always the same ones", () => {
  const slots = slotsOf("203.0.113.7", morning)
  assert.equal(new Set(slots).size, RUNS_PER_VISITOR)
  assert.deepEqual(slotsOf("203.0.113.7", night), slots)
})

test("all visitors of a day share one fixed set of slots", () => {
  const all = new Set(Array.from({ length: 2000 }, (_, i) => slotsOf(`visitor ${i}`, morning)).flat())
  assert.equal(all.size, RUNS_PER_DAY)
})

test("the next day has new slots", () => {
  const today = slotsOf("203.0.113.7", night)
  const tomorrow = slotsOf("203.0.113.7", new Date("2026-12-27T00:00:00Z"))
  assert.equal(new Set([...today, ...tomorrow]).size, 2 * RUNS_PER_VISITOR)
})

test("one IPv6 network is one visitor, however it is written", () => {
  const visitor = (ip: string) => visitorOf(new Headers({ "x-real-ip": ip }))
  assert.equal(visitor("2001:db8:0:1::1"), visitor("2001:DB8:0000:0001:ffff:ffff:ffff:ffff"))
  assert.notEqual(visitor("2001:db8:0:1::1"), visitor("2001:db8:0:2::1"))
  assert.equal(visitor("::1"), "0:0:0:0")
  assert.notEqual(visitor("203.0.113.7"), visitor("203.0.113.8"))
})
