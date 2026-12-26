import assert from "node:assert/strict"
import { test } from "node:test"
import { draftOf, scenarios } from "./scenarios.ts"
import { taxPerLine } from "./tax.ts"

test("each way to round", () => {
  const tax = (net: string, rounding: "down" | "up" | "half_up") => taxPerLine([{ line_net_amount: net, tax_rate: "1" }], rounding)
  assert.deepEqual(["49", "50", "100"].map((net) => tax(net, "down")), [0, 0, 1])
  assert.deepEqual(["49", "50", "100"].map((net) => tax(net, "half_up")), [0, 1, 1])
  assert.deepEqual(["49", "50", "100"].map((net) => tax(net, "up")), [1, 1, 1])
})

// The page says "one yen". The API rounds once per rate; taxPerLine is the
// way that is not allowed. Both are checked here for every rounding a seller
// can choose and for both rates that food has.
const oncePerRate = { down: Math.floor, up: Math.ceil, half_up: Math.round }

for (const [day, food] of [["2027-03-31", 8], ["2027-04-01", 1]] as const) {
  for (const rounding of ["down", "up", "half_up"] as const) {
    test(`rounding ${rounding} on every line is one yen off when food is taxed at ${food}%`, () => {
      const draft = draftOf(scenarios["jp-rounding"], "", new Date(`${day}T03:00:00Z`))
      const lines = draft.lines!.map((l) => ({ line_net_amount: String(Number(l.quantity) * Number(l.unit_price)), tax_rate: l.tax_rate! }))
      const right = [food, 10]
        .map((rate) => lines.filter((l) => Number(l.tax_rate) === rate).reduce((sum, l) => sum + Number(l.line_net_amount), 0) * rate)
        .reduce((sum, hundredths) => sum + oncePerRate[rounding](hundredths / 100), 0)
      assert.equal(Math.abs(taxPerLine(lines, rounding) - right), 1)
    })
  }
}
