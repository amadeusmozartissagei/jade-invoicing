import type { Metadata } from "next"
import { notFound } from "next/navigation"
import Link from "next/link"
import { ApiUnavailable } from "@/lib/api"
import type { Run } from "@/lib/run"
import { loadRun } from "@/lib/runs"
import { pathIn, texts, type Lang } from "@/lib/text"
import { RunView } from "./run-view"
import { Unavailable } from "./unavailable"

/** A run is somebody's, and there are many: search engines get the start page. */
export function runMetadata(lang: Lang): Metadata {
  return { title: texts[lang].meta.run, robots: { index: false }, alternates: { canonical: pathIn(lang) } }
}

export async function RunPage({ lang, params, searchParams }: { lang: Lang; params: Promise<{ run: string }>; searchParams: Promise<Record<string, unknown>> }) {
  const { run: id } = await params
  let run: Run | null
  try {
    run = await loadRun(id)
  } catch (error) {
    if (!(error instanceof ApiUnavailable)) throw error
    console.error(error.message)
    return <Unavailable lang={lang} />
  }
  if (!run) notFound()
  return <RunView key={id} initial={run} lang={lang} limited={"limit" in (await searchParams)} />
}

export function NotFoundPage({ lang }: { lang: Lang }) {
  const t = texts[lang].notices.notFound
  return (
    <div className="lost">
      <h1>{t.title}</h1>
      <p>{t.body}</p>
      <p>
        <Link className="button" href={pathIn(lang)}>
          {t.home}
        </Link>
      </p>
    </div>
  )
}
