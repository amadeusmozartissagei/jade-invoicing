"use client"
import { useEffect, useState } from "react"
import { ask } from "@/lib/ask"
import { labels } from "@/lib/labels"
import type { DocumentName, Run } from "@/lib/run"
import { scenarios } from "@/lib/scenarios"
import { texts, type Lang } from "@/lib/text"
import { Xml } from "./code"
import { PdfPage } from "./pdf-page"
import { Preview } from "./preview"

type View = "preview" | "pdf" | "xml"

export const fileUrl = (run: string, document: DocumentName, kind: string) => `/api/runs/${run}/files/${document}/${kind}`

/** The document of a run: from the API's JSON at first, as its PDF when that is there. */
export function Sheet({ run, lang }: { run: Run; lang: Lang }) {
  const t = texts[lang]
  const scenario = scenarios[run.scenario]
  // What the visitor chose, until a newer document appears.
  const [chosen, choose] = useState<{ which?: DocumentName; view?: View; of: number }>({ of: 0 })
  const documents = run.creditNote ? (["invoice", "credit-note"] as const) : (["invoice"] as const)
  const { which = documents.at(-1)!, view } = chosen.of === documents.length ? chosen : {}
  const document = which === "invoice" ? run.invoice : run.creditNote!
  const file = (kind: string) => run.files.find((f) => f.document === which && f.kind === kind)
  const pdf = file("pdf")
  const xml = file("xrechnung")
  const shown = view ?? (pdf?.status === "ready" ? "pdf" : "preview")
  const nameOf = (d: DocumentName) => {
    const doc = d === "invoice" ? run.invoice : run.creditNote!
    return `${labels[scenario.country].title[d === "invoice" ? "invoice" : "credit_note"]} ${doc.number ?? ""}`.trim()
  }
  const views: [View, string, boolean][] = [
    ["preview", t.sheet.preview, true],
    ["pdf", t.sheet.pdf, pdf?.status === "ready"],
    ...(scenario.country === "de" ? [["xml", t.sheet.xml, xml?.status === "ready"] as [View, string, boolean]] : []),
  ]

  return (
    <section className="sheet" aria-label={t.run.document}>
      <div className="sheet-bar">
        {documents.length > 1 && (
          <div role="group" aria-label={t.sheet.which} className="switch">
            {documents.map((d) => (
              <button key={d} type="button" aria-pressed={d === which} lang={labels[scenario.country].lang} onClick={() => choose({ which: d, view, of: documents.length })}>
                {nameOf(d)}
              </button>
            ))}
          </div>
        )}
        <div role="group" aria-label={t.sheet.view} className="switch">
          {views.map(([v, name, there]) => (
            <button key={v} type="button" aria-pressed={v === shown} disabled={!there} onClick={() => choose({ which, view: v, of: documents.length })}>
              {name}
            </button>
          ))}
        </div>
      </div>
      {shown === "pdf" ? (
        <PdfPage key={which} url={fileUrl(run.id, which, "pdf")} name={nameOf(which)} sha256={pdf?.sha256} t={t} />
      ) : shown === "xml" ? (
        <XmlFile key={which} url={fileUrl(run.id, which, "xrechnung")} label={`XRechnung, ${nameOf(which)}`} failed={t.notices.offline} />
      ) : (
        <Preview document={document} original={which === "credit-note" ? run.invoice : undefined} scenario={scenario} />
      )}
    </section>
  )
}

function XmlFile({ url, label, failed }: { url: string; label: string; failed: string }) {
  const [text, setText] = useState("")
  useEffect(() => {
    let stale = false
    ask(url)
      .then((r) => (r.ok ? r.text() : Promise.reject(new Error(`status ${r.status}`))))
      .then((xml) => stale || setText(xml))
      .catch(() => stale || setText(failed))
    return () => {
      stale = true
    }
  }, [url, failed])
  return (
    <div className="xml">
      <Xml text={text} label={label} />
    </div>
  )
}
