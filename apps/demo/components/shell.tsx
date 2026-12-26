import type { Metadata, Viewport } from "next"
import localFont from "next/font/local"
import Link from "next/link"
import type { ReactNode } from "react"
import { site } from "@/lib/site"
import { fileOnGitHub, pathIn, repository, texts, type Lang } from "@/lib/text"
import { LanguageLink } from "./language-link"
import { Strokes } from "./strokes"
import "@/app/globals.css"

const sans = localFont({
  src: [
    { path: "../fonts/zen-kaku-500.woff2", weight: "500" },
    { path: "../fonts/zen-kaku-900.woff2", weight: "900" },
  ],
  variable: "--sans",
  fallback: ["Hiragino Kaku Gothic ProN", "Yu Gothic", "Meiryo", "sans-serif"],
})
const code = localFont({ src: "../fonts/mplus-code-500.woff2", variable: "--code", weight: "500", fallback: ["ui-monospace", "Consolas", "monospace"], preload: false })

export const viewport: Viewport = { themeColor: "#e6efe4", colorScheme: "light" }

export function metadataOf(lang: Lang): Metadata {
  const { title, description } = texts[lang].meta
  return {
    metadataBase: site,
    title: { default: title, template: "%s | jade-invoicing" },
    description,
    alternates: { canonical: pathIn(lang), languages: { en: "/", ja: "/ja", "x-default": "/" } },
    openGraph: { title, description, url: pathIn(lang), siteName: "jade-invoicing", locale: lang === "en" ? "en_US" : "ja_JP", type: "website" },
    twitter: { card: "summary_large_image" },
  }
}

/** The document around every page of one language. */
export function Shell({ lang, children }: { lang: Lang; children: ReactNode }) {
  const t = texts[lang]
  return (
    <html lang={lang} className={`${sans.variable} ${code.variable}`}>
      <body>
        <a className="skip" href="#content">
          {t.skip}
        </a>
        <header className="site-header">
          <Link href={pathIn(lang)} className="brand" aria-label={t.nav.home}>
            <span className="brand-mark">
              <Strokes written={[true, true, true, true, true]} />
            </span>
            jade-invoicing
          </Link>
          <nav aria-label={t.nav.label}>
            <a href={fileOnGitHub("openapi/openapi.yaml")}>{t.nav.contract}</a>
            <a href={repository}>{t.nav.source}</a>
            <LanguageLink lang={lang} />
          </nav>
        </header>
        <main id="content" tabIndex={-1}>
          {children}
        </main>
        <footer className="site-footer">
          <p>
            {t.footer.by} <a href="https://hamza-pratama.is-a.dev">{t.footer.portfolio}</a>
          </p>
          <p>{t.footer.disclaimer}</p>
        </footer>
      </body>
    </html>
  )
}
