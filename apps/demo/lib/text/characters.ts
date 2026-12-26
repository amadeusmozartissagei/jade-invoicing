import { labels } from "../labels.ts"
import { countries, scenarios } from "../scenarios.ts"
import { texts } from "./index.ts"

/**
 * Every character the page can show, sorted: its own texts, the words on the
 * documents, what the API gives back about them, and all of ASCII and Latin-1
 * for JSON and German.
 */
export function characters(): string {
  const found = new Set<string>()
  const add = (value: unknown): void => {
    if (typeof value === "string") for (const c of value) found.add(c)
    // 1 and 2, because a text can depend on whether there is one or more.
    else if (typeof value === "function") for (const n of [1, 2]) add(String((value as (...args: number[]) => unknown)(n, n, n)))
    else if (value && typeof value === "object") Object.values(value).forEach(add)
  }
  for (let code = 0x20; code < 0x100; code++) if (code < 0x7f || code > 0x9f) found.add(String.fromCodePoint(code))
  add([texts, labels, countries, scenarios])
  add("年月日時分秒円ユーロ（協定世界時）−–—…·←→↓×①②③④⑤※€¥ 玉五画")
  found.delete("\u00ad")
  return [...found].sort().join("")
}
