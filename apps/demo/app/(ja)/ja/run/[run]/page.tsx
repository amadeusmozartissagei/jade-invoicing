import { runMetadata, RunPage } from "@/components/pages"

export const metadata = runMetadata("ja")

export default function Page({ params, searchParams }: PageProps<"/ja/run/[run]">) {
  return <RunPage lang="ja" params={params} searchParams={searchParams} />
}
