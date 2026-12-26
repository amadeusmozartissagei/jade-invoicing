// Draws the images that a link to the page shows, one for each language:
//   node scripts/social-image.ts
import { readFileSync, writeFileSync } from "node:fs"
import { chromium } from "@playwright/test"
import { texts } from "../lib/text/index.ts"

const font = (name: string) => `data:font/woff2;base64,${readFileSync(new URL(`../fonts/${name}.woff2`, import.meta.url)).toString("base64")}`
const icon = readFileSync(new URL("../app/icon.svg", import.meta.url), "utf8")
const strokes = [...icon.matchAll(/<(?:path fill="#(?!FAF5E9)|circle)[^>]*\/>/g)].map(([shape]) => shape).join("")

const browser = await chromium.launch()
for (const [lang, out] of [["en", "(en)"], ["ja", "(ja)/ja"]] as const) {
  const t = texts[lang]
  const page = await browser.newPage({ viewport: { width: 1200, height: 630 } })
  await page.setContent(`<!doctype html><html lang="${lang}"><style>
    @font-face { font-family: Zen; font-weight: 500; src: url(${font("zen-kaku-500")}) }
    @font-face { font-family: Zen; font-weight: 900; src: url(${font("zen-kaku-900")}) }
    body { margin: 0; height: 630px; box-sizing: border-box; padding: 64px; background: #e6efe4; color: #17150f; font: 500 28px/1.5 Zen;
      display: grid; grid-template-columns: 1fr 400px; gap: 56px; align-items: center }
    h1 { margin: 0; font-size: ${lang === "en" ? 100 : 72}px; line-height: ${lang === "en" ? 1 : 1.25}; font-weight: 900; letter-spacing: ${lang === "en" ? "-.025em" : 0}; word-break: auto-phrase }
    p { margin: 28px 0 0; padding-top: 24px; border-top: 6px double #e0282e }
    .cell { height: 400px; box-sizing: border-box; padding: 36px; background: #fbf8ee; border: 4px solid #0e8a5f }
    </style><div><h1>${t.hero.title}</h1><p><b>jade-invoicing</b><br>${lang === "en" ? "German and Japanese invoices through an API" : "日本とドイツの請求書を発行する API"}</p></div>
    <div class="cell"><svg viewBox="0 0 64 64">${strokes}</svg></div></html>`)
  await page.evaluate(() => document.fonts.ready)
  writeFileSync(new URL(`../app/${out}/opengraph-image.png`, import.meta.url), await page.screenshot())
  writeFileSync(new URL(`../app/${out}/opengraph-image.alt.txt`, import.meta.url), `${t.hero.title} jade-invoicing\n`)
}
await browser.close()
