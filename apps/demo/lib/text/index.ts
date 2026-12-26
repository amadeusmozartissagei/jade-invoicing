import { en, type Text } from "./en.ts"
import { ja } from "./ja.ts"

export type Lang = "en" | "ja"
export type { Text }

export const texts: Record<Lang, Text> = { en, ja }

/** The address of a page in a language: English has no prefix. */
export const pathIn = (lang: Lang, path = "/") => (lang === "en" ? path : path === "/" ? "/ja" : `/ja${path}`)

/** Sentences one after another. Japanese has no space between them. */
export const joined = (lang: Lang, ...sentences: string[]) => sentences.join(lang === "ja" ? "" : " ")

export const repository = "https://github.com/amadeusmozartissagei/jade-invoicing"
export const fileOnGitHub = (path: string) => `${repository}/blob/main/${path}`
