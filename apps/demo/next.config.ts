import type { NextConfig } from "next"

// The Content-Security-Policy is not here: it carries a nonce per request
// (proxy.ts). Vercel adds Strict-Transport-Security itself.
const headers = [
  { key: "X-Content-Type-Options", value: "nosniff" },
  { key: "X-Frame-Options", value: "DENY" },
  { key: "Referrer-Policy", value: "strict-origin-when-cross-origin" },
  { key: "Permissions-Policy", value: "camera=(), geolocation=(), microphone=(), payment=(), usb=()" },
  { key: "Cross-Origin-Opener-Policy", value: "same-origin" },
]

export default {
  poweredByHeader: false,
  agentRules: false,
  experimental: { agentUpgrade: false },
  // The only lockfile that counts is this one; the repository root has none.
  outputFileTracingRoot: import.meta.dirname,
  turbopack: { root: import.meta.dirname },
  // One copy in the server process, so that the receiver and the page share
  // its in-memory cache when they do not run on Vercel (lib/store.ts).
  serverExternalPackages: ["@vercel/functions"],
  headers: async () => [{ source: "/:path*", headers }],
} satisfies NextConfig
