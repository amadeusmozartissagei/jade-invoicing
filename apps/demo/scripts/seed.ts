// Gives the two demo tenants what the demo needs: the seller's details, a
// customer for each scenario, and one webhook endpoint that points to this
// app. Safe to run again: it changes what differs and creates what is missing.
//
//   JADE_API_URL=... JADE_DEMO_DE_KEY=... JADE_DEMO_JP_KEY=... DEMO_URL=https://... SECRETS_FILE=... node scripts/seed.ts
//
// A new signing secret is appended to SECRETS_FILE as JADE_DEMO_<COUNTRY>_WEBHOOK_SECRET.
// No key or secret is printed.
import { randomUUID } from "node:crypto"
import { appendFileSync } from "node:fs"
import { countries, scenarios, type Country } from "../lib/scenarios.ts"

const need = (name: string): string => {
  const value = process.env[name]
  if (!value) throw new Error(`${name} is not set`)
  return value
}
const api = need("JADE_API_URL")
const demo = need("DEMO_URL").replace(/\/$/, "")
const secretsFile = need("SECRETS_FILE")

type Json = Record<string, unknown>

for (const country of Object.keys(countries) as Country[]) {
  const prefix = `JADE_DEMO_${country.toUpperCase()}`
  const key = need(`${prefix}_KEY`)

  const send = async (method: string, path: string, body?: Json): Promise<Json> => {
    const response = await fetch(api + path, {
      method,
      headers: {
        Authorization: `Bearer ${key}`,
        ...(method === "POST" && { "Idempotency-Key": randomUUID() }),
        ...(body && { "Content-Type": method === "PATCH" ? "application/merge-patch+json" : "application/json" }),
      },
      body: body && JSON.stringify(body),
      signal: AbortSignal.timeout(20_000),
    })
    const answer = (await response.json()) as Json
    if (!response.ok) throw new Error(`${country}: ${method} ${path}: ${response.status} ${answer.code} ${answer.detail ?? ""}`)
    return answer
  }
  const list = async (path: string) => (await send("GET", path)).data as Json[]
  const say = (what: string) => console.log(`${country}: ${what}`)

  const tenant = await send("GET", "/v1/tenant")
  if (tenant.jurisdiction !== country.toUpperCase()) throw new Error(`${prefix}_KEY belongs to a ${tenant.jurisdiction} tenant`)

  await send("PUT", "/v1/seller-profile", countries[country].seller)
  say("seller profile set")

  for (const s of Object.values(scenarios).filter((s) => s.country === country)) {
    const [known] = await list(`/v1/customers?external_ref=${s.buyer.external_ref}`)
    if (known) await send("PATCH", `/v1/customers/${known.id}`, s.buyer)
    else await send("POST", "/v1/customers", s.buyer)
    say(`customer ${s.buyer.external_ref} ${known ? "checked" : "created"}`)
  }

  // One endpoint per tenant. An endpoint cannot be deleted, so one that is
  // switched off is used again before another is made.
  const url = `${demo}/api/webhooks/${country}`
  const endpoints = await list("/v1/webhook-endpoints")
  const mine = endpoints.find((e) => e.url === url) ?? endpoints.find((e) => !e.enabled)
  const settings = { url, event_types: [], enabled: true }
  if (mine && mine.url === url && process.env[`${prefix}_WEBHOOK_SECRET`]) {
    await send("PATCH", `/v1/webhook-endpoints/${mine.id}`, settings)
    say("webhook endpoint checked, secret kept")
    continue
  }
  if (mine) await send("PATCH", `/v1/webhook-endpoints/${mine.id}`, settings)
  const { secret } = mine
    ? await send("POST", `/v1/webhook-endpoints/${mine.id}/rotate-secret`)
    : await send("POST", "/v1/webhook-endpoints", settings)
  appendFileSync(secretsFile, `${prefix}_WEBHOOK_SECRET='${secret}'\n`, { mode: 0o600 })
  say(`webhook endpoint ${mine ? "pointed here, secret rotated" : "created"}`)
}
