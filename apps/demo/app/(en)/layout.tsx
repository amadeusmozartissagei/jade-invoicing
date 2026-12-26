import type { ReactNode } from "react"
import { metadataOf, Shell } from "@/components/shell"

export { viewport } from "@/components/shell"
export const metadata = metadataOf("en")

export default function Layout({ children }: { children: ReactNode }) {
  return <Shell lang="en">{children}</Shell>
}
