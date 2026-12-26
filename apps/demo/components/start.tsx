"use client"
import { useRouter } from "next/navigation"
import { useEffect, useState, useTransition } from "react"
import { ask, patience } from "@/lib/ask"
import type { Failure } from "@/lib/http"
import type { ScenarioId } from "@/lib/scenarios"
import { pathIn, texts, type Lang } from "@/lib/text"
import { Action } from "./action"

interface Props {
  scenario: ScenarioId
  lang: Lang
  /** The ID of the element that names the invoice. */
  describedBy?: string
  label?: string
}

/** Creates the draft of a scenario and goes to its run. */
export function Start({ scenario, lang, describedBy, label }: Props) {
  const t = texts[lang]
  const router = useRouter()
  const [leaving, leave] = useTransition()
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<"unavailable" | "limit" | null>(null)
  const [target, setTarget] = useState<string | null>(null)

  // The router waits for ever for a page that got lost. The browser does not.
  useEffect(() => {
    if (!leaving || !target) return
    const timer = setTimeout(() => location.assign(target), patience)
    return () => clearTimeout(timer)
  }, [leaving, target])

  function go(path: string) {
    setTarget(path)
    leave(() => router.push(path))
  }

  async function start() {
    setBusy(true)
    setProblem(null)
    try {
      const response = await ask(`/api/runs?scenario=${scenario}`, "POST")
      const answer = (await response.json()) as { run: string } | Failure
      if ("run" in answer) go(pathIn(lang, `/run/${answer.run}`))
      else if (answer.error === "limit" && answer.latest) go(pathIn(lang, `/run/${answer.latest}?limit`))
      else setProblem(answer.error === "limit" ? "limit" : "unavailable")
    } catch {
      setProblem("unavailable")
    }
    setBusy(false)
  }

  const working = busy || leaving
  return (
    <div className="start">
      <Action busy={working} onClick={start} describedBy={describedBy}>
        {working ? t.picker.starting : (label ?? t.picker.start)}
      </Action>
      <p role="status">
        {problem && (
          <>
            <strong>{t.notices[problem].title}</strong> {t.notices[problem].body}
          </>
        )}
      </p>
    </div>
  )
}
