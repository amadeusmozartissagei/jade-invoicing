"use client"
import Link from "next/link"
import { useEffect, useRef, useState } from "react"
import { ask } from "@/lib/ask"
import { moment, secondsBetween } from "@/lib/format"
import { waiting, type Run } from "@/lib/run"
import { scenarios, type ScenarioId } from "@/lib/scenarios"
import { joined, pathIn, texts, type Lang } from "@/lib/text"
import { Action } from "./action"
import { Journal } from "./journal"
import { Sheet } from "./sheet"
import { Start } from "./start"
import { Strokes } from "./strokes"
import { stepsOf } from "@/lib/steps"

/** After a run, the visitor sees the other country. */
const next: Record<ScenarioId, ScenarioId> = { "de-rates": "jp-rounding", "jp-rounding": "de-void", "de-void": "jp-return", "jp-return": "de-rates" }

interface Props {
  initial: Run
  lang: Lang
  /** The day's runs are used up, and this one is shown instead. */
  limited: boolean
}

export function RunView({ initial, lang, limited }: Props) {
  const t = texts[lang]
  const [run, setRun] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [trouble, setTrouble] = useState<"offline" | "unavailable" | null>(null)
  const pace = usePolling(run, setRun, setTrouble)
  const now = useRef<HTMLParagraphElement>(null)

  const scenario = scenarios[run.scenario]
  const { invoice } = run
  const step = invoice.status === "draft" ? "issue" : invoice.status === "issued" && scenario.voidReason ? "void" : null
  const steps = stepsOf(run)

  async function advance() {
    if (!step) return
    setBusy(true)
    setTrouble(null)
    try {
      let response = await ask(`/api/runs/${run.id}/${step}`, "POST")
      // Somebody else with this link was faster, or this is an old tab.
      if (response.status === 409) response = await ask(`/api/runs/${run.id}`)
      if (!response.ok) throw new Error(`status ${response.status}`)
      setRun((await response.json()) as Run)
      if (step === "void" || !scenario.voidReason) now.current?.focus()
    } catch {
      setTrouble("unavailable")
    }
    setBusy(false)
  }

  return (
    <div className="run">
      <p className="back">
        <Link href={pathIn(lang)}>← {t.run.back}</Link>
        <time dateTime={invoice.created_at}>{t.run.made(moment(invoice.created_at, lang))}</time>
      </p>
      {limited && (
        <div className="notice">
          <strong>{t.notices.limit.title}</strong>
          <p>{joined(lang, t.notices.limit.body, t.notices.limit.latest)}</p>
        </div>
      )}
      <header className="run-bar">
        <div className="cell">
          <Strokes written={steps.map((s) => s.done)} current={steps.findIndex((s) => !s.done)} />
        </div>
        <div className="run-words">
          <h1>{t.scenarios[run.scenario].title}</h1>
          <p ref={now} role="status" tabIndex={-1}>
            {trouble === "unavailable" ? joined(lang, t.notices.unavailable.title, t.notices.unavailable.body) : trouble === "offline" ? t.notices.offline : sentence(run, lang, pace)}
          </p>
        </div>
        <div className="run-action">
          {step ? (
            <Action busy={busy} onClick={advance} seal={step === "issue"}>
              {step === "issue"
                ? busy
                  ? t.run.actions.issuing
                  : t.run.actions.issue
                : busy
                  ? t.run.actions.voiding
                  : t.run.actions.void[run.scenario as "de-void" | "jp-return"]}
            </Action>
          ) : (
            run.complete && <Start key={next[run.scenario]} scenario={next[run.scenario]} lang={lang} label={t.run.actions.next(t.scenarios[next[run.scenario]].title)} />
          )}
        </div>
      </header>
      <div className="run-body">
        <Sheet run={run} lang={lang} />
        <Journal run={run} steps={steps} lang={lang} />
      </div>
    </div>
  )
}

function sentence(run: Run, lang: Lang, pace: Pace): string {
  const t = texts[lang].run.now
  if (run.invoice.status === "draft") return t.draft
  if (run.complete) {
    const first = run.events[0]?.delivery?.succeeded_at
    return first ? t.complete(secondsBetween(run.invoice.issued_at!, first)) : t.completePlain
  }
  if (run.files.some((f) => f.status === "failed")) return t.failed
  if (run.invoice.status === "issued" && scenarios[run.scenario].voidReason) return run.scenario === "de-void" ? t.toVoid : t.toReturn
  if (pace === "stopped") return t.stopped
  if (pace === "slow") return t.slow
  return run.creditNote ? t.voided : t.issued
}

type Pace = "normal" | "slow" | "stopped"

/** Asks for the run again while something is on its way: often at first, then less, and not for ever. */
function usePolling(run: Run, onRun: (run: Run) => void, onTrouble: (trouble: "offline" | "unavailable" | null) => void): Pace {
  const [pace, setPace] = useState<Pace>("normal")
  const active = waiting(run)
  const { id, invoice } = run
  const { status } = invoice
  useEffect(() => {
    if (!active) return
    const started = Date.now()
    let timer: ReturnType<typeof setTimeout>
    let stale = false
    async function look() {
      if (!document.hidden) {
        try {
          const response = await ask(`/api/runs/${id}`)
          if (stale) return
          if (response.ok) {
            onRun((await response.json()) as Run)
            onTrouble(null)
          } else onTrouble("unavailable")
        } catch {
          if (stale) return
          onTrouble("offline")
        }
      }
      plan()
    }
    function plan() {
      const waited = Date.now() - started
      setPace(waited > 300_000 ? "stopped" : waited > 45_000 ? "slow" : "normal")
      if (waited <= 300_000) timer = setTimeout(look, waited > 45_000 ? 6000 : 1500)
    }
    plan()
    return () => {
      stale = true
      clearTimeout(timer)
    }
    // A new document starts the clock again.
  }, [active, id, status, onRun, onTrouble])
  return active ? pace : "normal"
}

