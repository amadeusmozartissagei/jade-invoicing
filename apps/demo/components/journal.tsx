"use client"
import { useState, type ReactNode } from "react"
import { clock, kilobytes, money } from "@/lib/format"
import type { Run, RunEvent, RunFile } from "@/lib/run"
import { scenarios } from "@/lib/scenarios"
import type { Step, StepName } from "@/lib/steps"
import { taxPerLine } from "@/lib/tax"
import { labels } from "@/lib/labels"
import { joined, texts, type Lang, type Text } from "@/lib/text"
import { ExchangeView, HookView } from "./exchange"
import { fileUrl } from "./sheet"
import { Strokes } from "./strokes"

interface Props {
  run: Run
  steps: Step[]
  lang: Lang
}

/** The book of a run: one entry for each step, with what was sent and answered. */
export function Journal({ run, steps, lang }: Props) {
  const t = texts[lang]
  const { country, voidReason } = scenarios[run.scenario]
  const { invoice, creditNote, exchanges } = run
  // An exchange is open while its step is the newest, or as the visitor left it.
  const [touched, touch] = useState<Record<string, boolean>>({})
  const newest = creditNote ? "void" : invoice.status === "draft" ? "draft" : "issue"
  const toggle = (name: string, normally: boolean) => ({
    open: touched[name] ?? normally,
    onToggle: (open: boolean) => {
      if (open !== (touched[name] ?? normally)) touch((before) => ({ ...before, [name]: open }))
    },
  })
  const exchange = (name: Exclude<StepName, "webhook">, focus?: string[]) => {
    const x = exchanges[name]
    if (!x) return null
    const original = name === "files" || name === "log" || x.method === "POST"
    return (
      <>
        {!original && <p className="aside">{t.run.later}</p>}
        <ExchangeView exchange={x} lang={lang} focus={focus} {...toggle(name, name === newest)} />
      </>
    )
  }

  const entries: Record<StepName, () => ReactNode> = {
    draft: () => (
      <>
        <p>{t.run.draft}</p>
        <ul className="rates">
          {invoice.tax_breakdown.map((x) => (
            <li key={x.tax_rate}>{t.run.perRate(`${x.tax_rate}%`, money(x.taxable_amount, invoice.currency, lang), money(x.tax_amount, invoice.currency, lang))}</li>
          ))}
        </ul>
        {exchange("draft", ["tax_breakdown", "tax_total", "status"])}
      </>
    ),
    issue: () =>
      invoice.number ? (
        <>
          <p>{t.run.issue(invoice.number)}</p>
          {run.scenario === "jp-rounding" && <Rounding run={run} t={t} lang={lang} />}
          {exchange("issue", ["number", "status", "issued_at", "tax_rounding"])}
        </>
      ) : (
        <p>{t.run.issueWait}</p>
      ),
    void: () => {
      const kind = run.scenario === "jp-return" ? "jp-return" : "de-void"
      return creditNote ? (
        <>
          <p>{t.run.void[kind](creditNote.number!, invoice.number!)}</p>
          {exchange("void", ["preceding_invoice_id", "voided_at", "void_reason"])}
        </>
      ) : (
        <p>{t.run.voidWait[kind]}</p>
      )
    },
    files: () =>
      run.files.length ? (
        <>
          <p>{run.files.some((f) => f.status === "pending") ? t.run.filesPending : t.run.files}</p>
          <ul className="files">
            {run.files.map((f) => (
              <File key={f.document + f.kind} run={run} file={f} t={t} />
            ))}
          </ul>
          {run.files.some((f) => f.status === "failed") && <p className="aside">{t.run.fileFailed}</p>}
          {exchange("files", ["statuses"])}
        </>
      ) : (
        <p>{t.run.filesWait}</p>
      ),
    webhook: () =>
      run.events.length ? (
        <>
          <p>{hookSentence(run.events, t)}</p>
          {run.events.map((e, i) => (
            <div key={e.type} className="event">
              <EventLine event={e} t={t} />
              {e.hook && <HookView hook={e.hook} country={country} lang={lang} {...toggle(e.type, i === 0 && !voidReason)} />}
            </div>
          ))}
          {voidReason && exchange("log")}
        </>
      ) : (
        <p>{t.run.hookWait}</p>
      ),
    log: () => {
      const delivery = run.events[0]?.delivery
      return delivery?.status === "succeeded" ? (
        <>
          <p>{joined(lang, t.run.log(delivery.attempt_count), t.run.logMore)}</p>
          {exchange("log", ["status", "attempt_count", "last_response_status"])}
        </>
      ) : (
        <p>{run.events[0]?.forgotten ? t.run.hookOld : t.run.logWait}</p>
      )
    },
  }
  const names: Record<StepName, string | undefined> = {
    draft: t.strokes[0]?.name,
    issue: t.strokes[1]?.name,
    void: t.run.voidStroke[run.scenario === "jp-return" ? "jp-return" : "de-void"],
    files: t.strokes[2]?.name,
    webhook: t.strokes[3]?.name,
    log: t.strokes[4]?.name,
  }

  return (
    <section className="journal" aria-labelledby="journal-title">
      <h2 id="journal-title">{t.run.journal}</h2>
      <ol>
        {steps.map(({ name, done }, i) => (
          <li key={name} className={done ? "done" : "open"}>
            <div className="cell">
              <Strokes written={steps.map((s, j) => j <= i && s.done)} />
            </div>
            <div className="entry-body">
              <h3>{names[name]}</h3>
              {entries[name]()}
            </div>
          </li>
        ))}
      </ol>
    </section>
  )
}

function hookSentence(events: RunEvent[], t: Text): string {
  if (events.every((e) => e.forgotten)) return t.run.hookOld
  if (events.some((e) => !e.hook && e.delivery?.status !== "succeeded" && !e.forgotten)) return t.run.hookPending
  return events.some((e) => e.hook) ? t.run.hook : t.run.hookGone
}

function EventLine({ event: { type, hook, delivery }, t }: { event: RunEvent; t: Text }) {
  const at = hook?.receivedAt ?? delivery?.succeeded_at
  return (
    <p className="event-line">
      <span>{t.run.events[type] ?? type}</span> <code>{type}</code> {at && <time dateTime={at}>{clock(at)}</time>}
    </p>
  )
}

function File({ run, file, t }: { run: Run; file: RunFile; t: Text }) {
  const { country } = scenarios[run.scenario]
  const document = file.document === "invoice" ? run.invoice : run.creditNote
  const name = `${labels[country].title[file.document === "invoice" ? "invoice" : "credit_note"]} ${document?.number}`
  return (
    <li>
      <span>
        <b lang={labels[country].lang}>{name}</b> {file.kind === "xrechnung" ? t.run.fileNames.xrechnung : country === "de" ? t.run.fileNames.zugferd : t.run.fileNames.pdf}
      </span>
      {file.status === "ready" ? (
        <a href={`${fileUrl(run.id, file.document, file.kind)}?download`} download>
          {t.run.download} <small>{kilobytes(file.size ?? 0)}</small>
        </a>
      ) : (
        <span className={`file-${file.status}`}>{t.run.fileStatus[file.status]}</span>
      )}
    </li>
  )
}

/** The tax as the law wants it, next to the way it must not be done. */
function Rounding({ run: { invoice }, t, lang }: { run: Run; t: Text; lang: Lang }) {
  const { tax_rounding: rounding } = invoice
  if (rounding !== "down" && rounding !== "up" && rounding !== "half_up") return null
  const r = t.run.rounding
  return (
    <table className="rounding">
      <caption>{r.caption}</caption>
      <tbody>
        <tr>
          <th scope="row">
            {r.once} <small>{r.onceNote}</small>
          </th>
          <td>{money(invoice.tax_total, invoice.currency, lang)}</td>
        </tr>
        <tr className="wrong">
          <th scope="row">
            {r.line} <small>{r.lineNote}</small>
          </th>
          <td>{money(String(taxPerLine(invoice.lines, rounding)), invoice.currency, lang)}</td>
        </tr>
      </tbody>
      <tfoot>
        <tr>
          <td colSpan={2}>
            <a href="https://www.nta.go.jp/taxes/shiraberu/zeimokubetsu/shohi/keigenzeiritsu/pdf/qa/57.pdf">{r.source}</a>
          </td>
        </tr>
      </tfoot>
    </table>
  )
}
