// How often the demo can be run (ADR 0023, D3). Issued documents are never
// deleted, so the number of runs is what bounds the storage.
//
// Nothing is counted here. A day has a fixed set of idempotency keys, its
// slots, and a run starts by using one up: the API creates one draft per key,
// in the same transaction that stores the key. That holds across instances
// and cold starts. Each visitor may only use a few of the day's slots, picked
// by a hash of the day and the address, so neither is stored anywhere.
import { createHash } from "node:crypto"
import { RUNS_PER_DAY, RUNS_PER_VISITOR } from "./limits-public.ts"

/** The idempotency keys that a visitor may use today, in the order to try. */
export function slotsOf(visitor: string, now: Date): string[] {
  const day = now.toISOString().slice(0, 10)
  const slots = new Set<number>()
  for (let i = 0; slots.size < RUNS_PER_VISITOR; i++) {
    const hash = createHash("sha256").update(`${day}|${visitor}|${i}`).digest()
    slots.add(hash.readUInt32BE() % RUNS_PER_DAY)
  }
  return [...slots].map((slot) => slotKey(day, slot))
}

export function slotKey(day: string, slot: number): string {
  return `demo-${day}-${String(slot).padStart(2, "0")}`
}

/**
 * Who is asking. Vercel sets x-real-ip itself and overwrites what a client
 * sends. An IPv6 customer gets a whole /64, so that is one visitor.
 */
export function visitorOf(headers: Headers): string {
  const ip = headers.get("x-real-ip") ?? "local"
  if (!ip.includes(":") || ip.includes(".")) return ip
  const [head = "", tail] = ip.split("::")
  const left = head.split(":").filter(Boolean)
  const right = tail?.split(":").filter(Boolean) ?? []
  const groups = [...left, ...Array(Math.max(0, 8 - left.length - right.length)).fill("0"), ...right]
  return groups.slice(0, 4).map((g) => g.replace(/^0+(?=.)/, "").toLowerCase()).join(":")
}
