import "server-only"
import { ApiUnavailable } from "./api.ts"

/** What the page gets when a request to the demo's own server fails. */
export type Failure = { error: "not_found" | "unavailable" | "limit" | "forbidden" | "refused"; latest?: string | null }

export const fail = (status: number, body: Failure) => Response.json(body, { status, headers: { "Cache-Control": "no-store" } })
export const ok = (body: unknown, status = 200) => Response.json(body, { status, headers: { "Cache-Control": "no-store" } })

/** Turns an API that does not answer into a 502 and a line in the log. */
export async function guarded(handler: () => Promise<Response>): Promise<Response> {
  try {
    return await handler()
  } catch (error) {
    if (!(error instanceof ApiUnavailable)) throw error
    console.error(error.message)
    return fail(502, { error: "unavailable" })
  }
}

/** Other sites cannot start runs in the name of their visitors. */
export function fromElsewhere(request: Request): boolean {
  const site = request.headers.get("sec-fetch-site")
  return site !== null && site !== "same-origin"
}
