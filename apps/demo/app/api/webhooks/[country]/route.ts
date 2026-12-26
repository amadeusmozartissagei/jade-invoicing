import { hookKey } from "@/lib/runs"
import { keep, recall } from "@/lib/store"
import { verify, type Hook } from "@/lib/webhooks"

/**
 * Receives the events of one demo tenant. It answers 2xx only when the
 * signature and the time are right; the API repeats everything else.
 */
export async function POST(request: Request, { params }: RouteContext<"/api/webhooks/[country]">) {
  const { country } = await params
  const secret = country === "de" ? process.env.JADE_DEMO_DE_WEBHOOK_SECRET : country === "jp" ? process.env.JADE_DEMO_JP_WEBHOOK_SECRET : undefined
  if (country !== "de" && country !== "jp") return new Response(null, { status: 404 })
  if (!secret) {
    console.error(`no webhook secret for ${country}`)
    return new Response(null, { status: 503 })
  }

  let hook: Hook
  try {
    hook = verify(secret, request.headers, await request.text(), new Date())
  } catch {
    return new Response(null, { status: 401 })
  }
  // Delivery is at least once: a repeat keeps the time of the first arrival.
  const key = hookKey(hook.event.data.id, hook.event.type)
  if ((await recall<Hook>(key))?.id !== hook.id) await keep(key, hook)
  return new Response(null, { status: 204 })
}
