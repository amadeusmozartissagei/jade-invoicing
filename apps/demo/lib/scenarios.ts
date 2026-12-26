// What the demo issues. A visitor chooses one of these four invoices and
// nothing else: no text from a visitor ever reaches the API. All companies,
// people, and numbers are invented.
import type { components } from "./openapi.gen.ts"

type Schemas = components["schemas"]
export type Country = "de" | "jp"
export type ScenarioId = "de-rates" | "de-void" | "jp-rounding" | "jp-return"

type Line = Schemas["InvoiceLineInput"] & { food?: true }

export interface Scenario {
  id: ScenarioId
  country: Country
  /** Each scenario has a buyer of its own, so a run is found by its buyer. */
  buyer: Schemas["CustomerCreate"] & { external_ref: string }
  lines: Line[]
  /** Set when the run ends with a void; printed nowhere, stored by the API. */
  voidReason?: string
}

export const countries: Record<Country, { timeZone: string; terms: string; note: string; seller: Schemas["SellerProfileInput"] }> = {
  de: {
    timeZone: "Europe/Berlin",
    terms: "Zahlbar innerhalb von 30 Tagen ohne Abzug.",
    note: "Muster einer Demo-Seite. Alle Angaben sind erfunden.",
    seller: {
      legal_name: "Muster Software GmbH",
      address_line1: "Musterstraße 5",
      city: "München",
      post_code: "80331",
      country_code: "DE",
      vat_id: "DE000000001",
      contact_name: "Erika Muster",
      contact_phone: "+49 89 0000000",
      contact_email: "rechnung@muster-software.example",
      // A dummy from KoSIT's test suite: the check digits are right, and no
      // bank has the code 00000000.
      iban: "DE79 0000 0000 1234 5678 90",
      account_name: "Muster Software GmbH",
    },
  },
  jp: {
    timeZone: "Asia/Tokyo",
    terms: "発行日から30日以内にお支払いください。",
    note: "デモ用の見本です。会社名・商品・番号はすべて架空のものです。",
    seller: {
      legal_name: "見本茶舗株式会社",
      address_line1: "見本町1-2-3",
      city: "東京都見本区",
      post_code: "100-0000",
      country_code: "JP",
      jp_registration_number: "T0000000000000",
    },
  },
}

export const scenarios: Record<ScenarioId, Scenario> = {
  "de-rates": {
    id: "de-rates",
    country: "de",
    buyer: {
      external_ref: "demo-de-rates",
      kind: "business",
      name: "Beispiel Handels GmbH",
      address_line1: "Beispielallee 12",
      city: "Berlin",
      post_code: "10115",
      country_code: "DE",
      email: "rechnungseingang@beispiel-handel.example",
    },
    lines: [
      { name: "Beratung", quantity: "12.5", unit_code: "HUR", unit_price: "96.00", tax_rate: "19" },
      { name: "Fachbuch", quantity: "3", unit_price: "37.29", tax_rate: "7" },
    ],
  },
  "de-void": {
    id: "de-void",
    country: "de",
    buyer: {
      external_ref: "demo-de-void",
      kind: "business",
      name: "Probewerk AG",
      address_line1: "Am Probekai 7",
      city: "Hamburg",
      post_code: "20095",
      country_code: "DE",
      email: "rechnungseingang@probewerk.example",
    },
    lines: [{ name: "Softwarelizenz, 12 Monate", quantity: "1", unit_price: "1188.00", tax_rate: "19" }],
    voidReason: "Falscher Leistungsumfang berechnet",
  },
  "jp-rounding": {
    id: "jp-rounding",
    country: "jp",
    buyer: {
      external_ref: "demo-jp-rounding",
      kind: "business",
      name: "サンプル商事株式会社",
      address_line1: "例示町4-5-6",
      city: "大阪府例示市",
      post_code: "530-0000",
      country_code: "JP",
    },
    // The food is priced so that tax per line and tax per rate differ by one
    // yen, whichever way the seller rounds and at both food rates
    // (lib/tax.test.ts).
    lines: [
      { name: "煎茶 100g", quantity: "3", unit_price: "1481", tax_rate: "", food: true },
      { name: "玉露 50g", quantity: "2", unit_price: "1171", tax_rate: "", food: true },
      { name: "和菓子詰合せ", quantity: "3", unit_price: "2181", tax_rate: "", food: true },
      { name: "湯のみ", quantity: "1", unit_price: "3980", tax_rate: "10" },
      { name: "配送料", quantity: "1", unit_price: "1000", tax_rate: "10" },
    ],
  },
  "jp-return": {
    id: "jp-return",
    country: "jp",
    buyer: {
      external_ref: "demo-jp-return",
      kind: "business",
      name: "サンプル旅館株式会社",
      address_line1: "見本通7-8",
      city: "京都府例示市",
      post_code: "600-0000",
      country_code: "JP",
    },
    lines: [
      { name: "抹茶 40g", quantity: "10", unit_price: "1250", tax_rate: "", food: true },
      { name: "茶筅", quantity: "5", unit_price: "2480", tax_rate: "10" },
    ],
    voidReason: "商品の返品",
  },
}

export function scenarioOf(id: unknown): Scenario | undefined {
  return typeof id === "string" && Object.hasOwn(scenarios, id) ? scenarios[id as ScenarioId] : undefined
}

/**
 * Japan's rate for food: 1% from 1 April 2027 to 31 March 2029, otherwise 8%
 * (docs/domain/japan-qualified-invoice.md, "Tax rates").
 */
export function foodRate(date: string): string {
  return date >= "2027-04-01" && date <= "2029-03-31" ? "1" : "8"
}

/** The date in a time zone, as YYYY-MM-DD. */
export function dateIn(timeZone: string, at: Date): string {
  return new Intl.DateTimeFormat("sv-SE", { timeZone, dateStyle: "short" }).format(at)
}

/** The body of `POST /v1/invoices`: supplied today, due in 30 days. */
export function draftOf(s: Scenario, customerId: string, now: Date): Schemas["InvoiceCreate"] {
  const { timeZone, terms, note } = countries[s.country]
  const today = dateIn(timeZone, now)
  return {
    customer_id: customerId,
    supply_date: today,
    due_date: dateIn(timeZone, new Date(now.getTime() + 30 * 86_400_000)),
    payment_terms: terms,
    note,
    lines: s.lines.map(({ food, ...line }) => (food ? { ...line, tax_rate: foodRate(today) } : line)),
  }
}
