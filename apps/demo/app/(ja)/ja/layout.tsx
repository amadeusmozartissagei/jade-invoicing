import type { ReactNode } from "react"
import { metadataOf, Shell } from "@/components/shell"

export { viewport } from "@/components/shell"
export const metadata = metadataOf("ja")

export default function Layout({ children }: { children: ReactNode }) {
  return <Shell lang="ja">{children}</Shell>
}
