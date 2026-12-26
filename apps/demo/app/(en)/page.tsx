import { connection } from "next/server"
import { Landing } from "@/components/landing"

export default async function Page() {
  await connection() // the policy's nonce is new for each request (proxy.ts)
  return <Landing lang="en" />
}
