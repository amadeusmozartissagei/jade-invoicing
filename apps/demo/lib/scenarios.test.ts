import assert from "node:assert/strict"
import { test } from "node:test"
import { draftOf, foodRate, scenarioOf, scenarios } from "./scenarios.ts"

const customer = "0b6c8e1d-2f3a-4b5c-9d6e-7f8a9b0c1d2e"

test("only the four scenarios have a name", () => {
  for (const id of Object.keys(scenarios)) assert.equal(scenarioOf(id)?.id, id)
  for (const id of ["", "de", "toString", "__proto__", "constructor", null, 1]) assert.equal(scenarioOf(id), undefined)
})

test("each scenario has a buyer of its own", () => {
  const refs = Object.values(scenarios).map((s) => s.buyer.external_ref)
  assert.equal(new Set(refs).size, refs.length)
})

test("food is taxed at 1% from April 2027 to March 2029", () => {
  assert.deepEqual(["2027-03-31", "2027-04-01", "2029-03-31", "2029-04-01"].map(foodRate), ["8", "1", "1", "8"])
})

test("a draft is supplied today where the seller is", () => {
  const evening = new Date("2027-03-31T15:30:00Z") // already 1 April in Tokyo
  const german = draftOf(scenarios["de-rates"], customer, evening)
  const japanese = draftOf(scenarios["jp-return"], customer, evening)
  assert.equal(german.supply_date, "2027-03-31")
  assert.equal(japanese.supply_date, "2027-04-01")
  assert.equal(japanese.due_date, "2027-05-01")
  assert.deepEqual(german.lines?.map((l) => l.tax_rate), ["19", "7"])
  assert.deepEqual(japanese.lines?.map((l) => l.tax_rate), ["1", "10"])
})

test("a draft holds nothing but the contract's fields", () => {
  const fields = new Set(["name", "quantity", "unit_code", "unit_price", "tax_rate"])
  for (const s of Object.values(scenarios)) {
    for (const line of draftOf(s, customer, new Date()).lines ?? []) {
      assert.deepEqual(Object.keys(line).filter((k) => !fields.has(k)), [])
    }
  }
})
