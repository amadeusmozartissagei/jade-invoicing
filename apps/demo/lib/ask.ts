/**
 * How long the page waits for its own server. An answer that gets lost on the
 * way is not an error for the browser: it would wait for ever. The server
 * gives up on a request to the API sooner (lib/api.ts), so it can still say so.
 */
export const patience = 15_000

/** fetch for the browser that fails when no answer comes. */
export function ask(path: string, method: "GET" | "POST" = "GET"): Promise<Response> {
  return fetch(path, { method, signal: AbortSignal.timeout(patience) })
}
