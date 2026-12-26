import assert from "node:assert/strict"
import { readFileSync } from "node:fs"
import { test } from "node:test"
import { characters } from "./characters.ts"

test("the font files have every character of the page (npm run fonts)", () => {
  const inFonts = new Set(readFileSync(new URL("../../fonts/characters.txt", import.meta.url), "utf8"))
  assert.deepEqual([...characters()].filter((c) => !inFonts.has(c)), [])
})
