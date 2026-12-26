import AxeBuilder from "@axe-core/playwright"
import { expect, test as base, type Page } from "@playwright/test"
import { RUNS_PER_DAY } from "../lib/limits-public.ts"
import { slotsOf } from "../lib/limits.ts"

/** An address whose slots of today pass a check, so that tests never take each other's. */
function visitorWith(check: (slots: number[]) => boolean): string {
  for (let i = 0; ; i++) {
    const ip = `198.51.${i >> 8}.${i & 255}`
    if (check(slotsOf(ip, new Date()).map((key) => Number(key.slice(-2))))) return ip
  }
}
const lastFour = RUNS_PER_DAY - 4
/** A visitor for one test. Two tests in the same country need different numbers, 0 to 7. */
export const visitor = (n: number) => ({ "x-real-ip": visitorWith(([first]) => first === n) })
/** A visitor who only has the slots that no other test starts with. */
export const greedyVisitor = () => ({ "x-real-ip": visitorWith((slots) => slots.every((s) => s >= lastFour)) })

/** Any error in the console fails the test; one that the policy blocked is one of them. */
export const test = base.extend<{ quiet: { allow: RegExp[] } }>({
  quiet: [
    async ({ page }, use) => {
      const errors: string[] = []
      const quiet = { allow: [] as RegExp[] }
      page.on("console", (m) => m.type() === "error" && errors.push(m.text()))
      page.on("pageerror", (e) => errors.push(String(e)))
      await use(quiet)
      expect(errors.filter((e) => !quiet.allow.some((a) => a.test(e)))).toEqual([])
    },
    { auto: true },
  ],
})

export async function accessible(page: Page) {
  // Colours are measured when nothing moves any more.
  await page.waitForFunction(() => document.getAnimations().every((a) => a.playState === "finished"))
  const { violations } = await new AxeBuilder({ page }).analyze()
  expect(violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([])
}

/** Moves the focus with the Tab key until it is on something with this name. */
export async function tabTo(page: Page, name: string | RegExp) {
  for (let i = 0; i < 60; i++) {
    await page.keyboard.press("Tab")
    const focused = page.locator(":focus")
    if ((await focused.count()) && (await focused.evaluate((e) => e.textContent?.trim() ?? "")).match(name)) {
      await expect(focused).toHaveCSS("outline-style", "solid")
      return
    }
  }
  throw new Error(`the Tab key never reached ${name}`)
}
