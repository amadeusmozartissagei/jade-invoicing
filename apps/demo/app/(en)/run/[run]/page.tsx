import { runMetadata, RunPage } from "@/components/pages"

export const metadata = runMetadata("en")

export default function Page({ params, searchParams }: PageProps<"/run/[run]">) {
  return <RunPage lang="en" params={params} searchParams={searchParams} />
}
