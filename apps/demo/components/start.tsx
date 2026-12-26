"use client"
import { useRouter } from "next/navigation"
import { useState, useTransition } from "react"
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

  async function start() {
    setBusy(true)
    setProblem(null)
    try {
      const response = await fetch(`/api/runs?scenario=${scenario}`, { method: "POST" })
      const answer = (await response.json()) as { run: string } | Failure
      if ("run" in answer) leave(() => router.push(pathIn(lang, `/run/${answer.run}`)))
      else if (answer.error === "limit" && answer.latest) leave(() => router.push(pathIn(lang, `/run/${answer.latest}?limit`)))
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
