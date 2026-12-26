import "server-only"
import { getCache } from "@vercel/functions"

// What the API does not keep for us: the events the receiver got, and the
// original answers to a run's POST requests. Vercel's Runtime Cache may drop
// entries at any time, so everything that reads from here has another way to
// tell the story (lib/runs.ts). On another host than Vercel it is this
// process's memory.
const cache = getCache({ namespace: "demo" })
const ttl = 30 * 86_400

export async function keep(key: string, value: unknown): Promise<void> {
  try {
    await cache.set(key, value, { ttl })
  } catch (error) {
    console.error("runtime cache: set", error)
  }
}

export async function recall<T>(key: string): Promise<T | null> {
  try {
    return ((await cache.get(key)) as T | undefined) ?? null
  } catch (error) {
    console.error("runtime cache: get", error)
    return null
  }
}
