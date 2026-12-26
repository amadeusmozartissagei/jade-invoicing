"use client"
import { useRouter } from "next/navigation"
import { useTransition } from "react"
import { texts, type Lang } from "@/lib/text"
import { Action } from "./action"

export function Unavailable({ lang }: { lang: Lang }) {
  const t = texts[lang].notices.unavailable
  const router = useRouter()
  const [busy, retry] = useTransition()
  return (
    <div className="lost">
      <h1>{t.title}</h1>
      <p>{t.body}</p>
      <p>
        <Action busy={busy} onClick={() => retry(() => router.refresh())}>
          {t.retry}
        </Action>
      </p>
    </div>
  )
}
