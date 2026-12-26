"use client"
import { usePathname } from "next/navigation"
import { pathIn, texts, type Lang } from "@/lib/text"

/** The same page in the other language. A full load, because `lang` changes. */
export function LanguageLink({ lang }: { lang: Lang }) {
  const other = lang === "en" ? "ja" : "en"
  const path = usePathname().replace(/^\/ja(?=\/|$)/, "") || "/"
  return (
    <a href={pathIn(other, path)} hrefLang={other} lang={other} className="language">
      {texts[lang].nav.other}
    </a>
  )
}
