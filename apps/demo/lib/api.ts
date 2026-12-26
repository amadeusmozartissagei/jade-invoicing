import "server-only"
import type { components } from "./openapi.gen.ts"
import type { Country } from "./scenarios.ts"

export type Schemas = components["schemas"]

/** One request to the API and its answer, as the page shows it. */
export interface Exchange<T = unknown> {
  method: "GET" | "POST"
  path: string
  /** Without Authorization: the page prints a placeholder, never the key. */
  requestHeaders: Record<string, string>
  requestBody: unknown
  status: number
  responseHeaders: Record<string, string>
  body: T
  ms: number
  at: string
}

/** The API did not answer, or not in a way the demo can continue from. */
export class ApiUnavailable extends Error {}

const shownHeaders = ["content-type", "location", "etag", "idempotent-replayed", "request-id"]

interface Options {
  body?: unknown
  idempotencyKey?: string
}

/** Calls the API as one of the two demo tenants. */
export async function call<T>(country: Country, method: "GET" | "POST", path: string, options: Options = {}): Promise<Exchange<T>> {
  const requestHeaders: Record<string, string> = {}
  if (options.idempotencyKey) requestHeaders["Idempotency-Key"] = `"${options.idempotencyKey}"`
  if (options.body !== undefined) requestHeaders["Content-Type"] = "application/json"
  const at = new Date()
  const started = performance.now()
  let response: Response
  let body: unknown
  try {
    response = await fetch(new URL(path, setting("JADE_API_URL")), {
      method,
      headers: { ...requestHeaders, Authorization: `Bearer ${setting(country === "de" ? "JADE_DEMO_DE_KEY" : "JADE_DEMO_JP_KEY")}` },
      body: options.body === undefined ? undefined : JSON.stringify(options.body),
      cache: "no-store",
      signal: AbortSignal.timeout(12_000),
    })
    body = await response.json()
  } catch (cause) {
    throw new ApiUnavailable(`${method} ${path}: no usable answer`, { cause })
  }
  return {
    method,
    path,
    requestHeaders,
    requestBody: options.body ?? null,
    status: response.status,
    responseHeaders: Object.fromEntries(shownHeaders.flatMap((h) => (response.headers.has(h) ? [[h, response.headers.get(h)!]] : []))),
    body: body as T,
    ms: Math.round(performance.now() - started),
    at: at.toISOString(),
  }
}

/** Like call, for requests that have to succeed. */
export async function read<T>(country: Country, path: string): Promise<Exchange<T>> {
  const x = await call<T>(country, "GET", path)
  if (x.status !== 200) throw new ApiUnavailable(`GET ${path}: status ${x.status}`)
  return x
}

function setting(name: string): string {
  const value = process.env[name]
  if (!value) throw new Error(`${name} is not set`)
  return value
}
