import { Webhook } from "standardwebhooks"
import type { components } from "./openapi.gen.ts"

export type Event = components["schemas"]["Event"]

/** An event as it arrived, after its signature was checked. */
export interface Hook {
  id: string
  timestamp: string
  signature: string
  receivedAt: string
  event: Event
}

/**
 * Checks a delivery with the official library: the signature over ID, time,
 * and body, and a timestamp within 5 minutes. Throws when either is wrong.
 */
export function verify(secret: string, headers: Headers, body: string, now: Date): Hook {
  const header = (name: string) => headers.get(name) ?? ""
  const signed = {
    "webhook-id": header("webhook-id"),
    "webhook-timestamp": header("webhook-timestamp"),
    "webhook-signature": header("webhook-signature"),
  }
  const event = new Webhook(secret).verify(body, signed) as Event
  return {
    id: signed["webhook-id"],
    timestamp: signed["webhook-timestamp"],
    signature: signed["webhook-signature"],
    receivedAt: now.toISOString(),
    event,
  }
}
