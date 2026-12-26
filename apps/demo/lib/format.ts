// Amounts and dates as text. Written out instead of Intl, so that the server
// and every browser give the same characters.
import type { Country } from "./scenarios.ts"
import type { Lang } from "./text/index.ts"

const group = (digits: string, separator: string) => digits.replace(/\B(?=(\d{3})+$)/g, separator)

function parts(amount: string, digits: number): [sign: string, whole: string, decimals: string] {
  const [whole = "", decimals = ""] = Math.abs(Number(amount)).toFixed(digits).split(".")
  return [Number(amount) < 0 ? "−" : "", whole, decimals]
}

/** An amount in a sentence of the page. */
export function money(amount: string, currency: string, lang: Lang): string {
  const [sign, whole, decimals] = parts(amount, currency === "JPY" ? 0 : 2)
  const number = group(whole, ",") + (decimals && `.${decimals}`)
  if (lang === "ja") return `${sign}${number}${currency === "JPY" ? "円" : "ユーロ"}`
  return `${sign}${currency === "JPY" ? "¥" : "€"}${number}`
}

/** An amount or a quantity as the document writes it. */
export function plain(amount: string, country: Country, digits = country === "jp" ? 0 : 2): string {
  const [sign, whole, decimals] = parts(amount, digits)
  const [thousands, point] = country === "de" ? [".", ","] : [",", "."]
  return sign + group(whole, thousands) + (decimals && point + decimals)
}

/** YYYY-MM-DD as the document writes it. */
export function documentDate(date: string, country: Country): string {
  const [y, m, d] = date.split("-")
  return country === "de" ? `${d}.${m}.${y}` : `${y}年${Number(m)}月${Number(d)}日`
}

const months = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"]

/** A moment in a sentence of the page, in UTC. */
export function moment(iso: string, lang: Lang): string {
  const at = new Date(iso)
  const time = iso.slice(11, 16)
  return lang === "ja"
    ? `${at.getUTCFullYear()}年${at.getUTCMonth() + 1}月${at.getUTCDate()}日 ${time}（協定世界時）`
    : `${at.getUTCDate()} ${months[at.getUTCMonth()]} ${at.getUTCFullYear()}, ${time} UTC`
}

export const clock = (iso: string) => `${iso.slice(11, 19)} UTC`

export const kilobytes = (bytes: number) => `${(bytes / 1000).toFixed(1)} kB`

/** Seconds between two moments, with one decimal. */
export const secondsBetween = (from: string, to: string) => (Math.max(0, Date.parse(to) - Date.parse(from)) / 1000).toFixed(1)
