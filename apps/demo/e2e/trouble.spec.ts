import { expect } from "@playwright/test"
import { RUNS_PER_VISITOR } from "../lib/limits-public.ts"
import type { Run } from "../lib/run.ts"
import { accessible, greedyVisitor, test, visitor } from "./setup.ts"

const nobody = "00000000-0000-4000-8000-000000000000"

test.describe("a visitor who has used up the day", () => {
  test.use({ extraHTTPHeaders: greedyVisitor() })

  test("sees the most recent finished run instead", async ({ page, quiet }) => {
    quiet.allow.push(/429/)
    const { run } = (await (await page.request.post("/api/runs?scenario=jp-rounding")).json()) as { run: string }
    await page.request.post(`/api/runs/${run}/issue`)
    await expect.poll(async () => ((await (await page.request.get(`/api/runs/${run}`)).json()) as Run).complete, { timeout: 30_000 }).toBe(true)
    // All at once, as somebody would who wants more than their share.
    const statuses = await Promise.all(Array.from({ length: 10 }, async () => (await page.request.post("/api/runs?scenario=jp-return")).status()))
    expect(statuses.filter((s) => s === 201)).toHaveLength(RUNS_PER_VISITOR - 1)
    expect(statuses.filter((s) => s === 429)).toHaveLength(10 - (RUNS_PER_VISITOR - 1))

    await page.goto("/")
    await page.getByRole("article", { name: "One yen that matters" }).getByRole("button").click()
    await expect(page.getByText("Today's runs are used up.")).toBeVisible()
    await expect(page.getByRole("status").first()).toContainText("Finished.")
    await expect(page.getByRole("button", { name: "Issue the invoice" })).toHaveCount(0)
    await accessible(page)
  })
})

test.describe("a hostile visitor", () => {
  test.use({ extraHTTPHeaders: visitor(2) })

  test("cannot make the demo do anything but its four runs", async ({ request }) => {
    const post = async (path: string, headers = {}) => (await request.post(path, { headers })).status()
    expect(await post("/api/runs?scenario=__proto__")).toBe(404)
    expect(await post("/api/runs")).toBe(404)
    expect(await post("/api/runs?scenario=de-rates", { "Sec-Fetch-Site": "cross-site" })).toBe(403)

    const { run } = (await (await request.post("/api/runs?scenario=de-void")).json()) as { run: string }
    expect(await post(`/api/runs/${run}/void`)).toBe(409) // before it is issued
    expect(await post(`/api/runs/${run}/correct`)).toBe(404)
    const numbers = await Promise.all([1, 2, 3].map(async () => ((await (await request.post(`/api/runs/${run}/issue`)).json()) as Run).invoice?.number))
    expect(new Set(numbers.filter(Boolean)).size).toBe(1)

    for (const id of [`de-${nobody}`, run.replace("de-", "jp-"), "de-..%2Fcustomers"]) {
      expect((await request.get(`/api/runs/${id}`)).status()).toBe(404)
      expect((await request.get(`/api/runs/${id}/files/invoice/pdf`)).status()).toBe(404)
      expect(await post(`/api/runs/${id}/issue`)).toBe(404)
    }
    expect((await request.get(`/api/runs/${run}/files/credit-note/pdf`)).status()).toBe(404)
  })

  test("cannot send an event of their own", async ({ request }) => {
    const headers = { "webhook-id": "1", "webhook-timestamp": String(Math.floor(Date.now() / 1000)), "webhook-signature": "v1,bm90IHJlYWw=" }
    expect((await request.post("/api/webhooks/de", { headers, data: { type: "invoice.issued", data: { id: nobody } } })).status()).toBe(401)
    expect((await request.post("/api/webhooks/de", { data: {} })).status()).toBe(401)
    expect((await request.post("/api/webhooks/fr", { headers, data: {} })).status()).toBe(404)
  })

  test("finds no secret in what the browser gets, and cannot run a script of their own", async ({ page, quiet }) => {
    quiet.allow.push(/Content Security Policy/, /404/)
    const texts: Promise<string>[] = []
    page.on("response", (r) => /javascript|html|json/.test(r.headers()["content-type"] ?? "") && texts.push(r.text().catch(() => "")))
    await page.goto("/", { waitUntil: "networkidle" })
    const all = (await Promise.all(texts)).join("\n")
    expect(all.length).toBeGreaterThan(100_000)
    expect(all).not.toMatch(/jade_sk_|whsec_|JADE_DEMO|JADE_API/)

    const ran = await page.evaluate(() => {
      const script = document.createElement("div")
      script.innerHTML = `<img src="x" onerror="window.mine = 1">`
      document.body.append(script)
      return new Promise((resolve) => setTimeout(() => resolve("mine" in window), 500))
    })
    expect(ran).toBe(false)
  })
})

test.describe("when something fails", () => {
  test.use({ extraHTTPHeaders: visitor(3) })

  test("the start page says that the API does not answer, and works again after", async ({ page, quiet }) => {
    quiet.allow.push(/502/)
    await page.route("/api/runs?*", (route) => route.fulfill({ status: 502, json: { error: "unavailable" } }), { times: 1 })
    await page.goto("/")
    const article = page.getByRole("article", { name: "Two tax rates on one invoice" })
    await article.getByRole("button").click()
    await expect(article.getByRole("status")).toContainText("The API does not answer right now.")
    await accessible(page)
    await article.getByRole("button").click()
    await page.waitForURL(/\/run\/de-/)
  })

  test("a run names the file that could not be made, and survives a lost connection", async ({ page, quiet }) => {
    quiet.allow.push(/ERR_FAILED/)
    await page.goto("/")
    await page.getByRole("article", { name: "One yen that matters" }).getByRole("button").click()
    await page.waitForURL(/\/run\/jp-/)
    let asked = 0
    await page.route(/\/api\/runs\/jp-[^/]+$/, async (route) => {
      if (++asked === 1) return route.abort()
      const response = await route.fetch()
      const run = (await response.json()) as Run
      // Playwright plays the API whose renderer failed for good.
      await route.fulfill({ response, json: { ...run, complete: false, files: run.files.map((f) => ({ ...f, status: "failed" })) } })
    })
    await page.getByRole("button", { name: "Issue the invoice" }).click()
    await expect(page.getByRole("status").first()).toContainText("The connection is slow or gone.")
    await expect(page.getByRole("status").first()).toContainText("one of its files could not be made")
    await expect(page.getByText("Could not be made", { exact: true })).toBeVisible()
    await accessible(page)
    await page.unrouteAll({ behavior: "ignoreErrors" })
  })

  test("an address that is no run says so", async ({ page, quiet }) => {
    quiet.allow.push(/404/)
    for (const [path, words] of [[`/run/de-${nobody}`, "There is no such run."], ["/nothing", "There is no such run."], [`/ja/run/x`, "この実行は見つかりませんでした。"]]) {
      expect((await page.goto(path!))?.status()).toBe(404)
      await expect(page.getByRole("heading", { level: 1 })).toHaveText(words!)
    }
    await accessible(page)
  })
})

// For the browser this is not an error: without a limit of its own, the page would wait for ever.
test.describe("when an answer never comes", () => {
  test.use({ extraHTTPHeaders: visitor(4) })
  test.slow() // Each lost answer takes the page's whole patience (lib/ask.ts).
  const lost = () => {}

  test("a lost answer gives the button back, and a lost page is loaded again", async ({ page }) => {
    await page.route("/api/runs?*", lost, { times: 1 })
    await page.goto("/")
    const article = page.getByRole("article", { name: "An invoice that has to be voided" })
    await article.getByRole("button").click()
    await expect(article.getByRole("status")).toContainText("The API does not answer right now.")

    await page.route((url) => url.pathname.startsWith("/run/") && url.searchParams.has("_rsc"), lost)
    await article.getByRole("button").click()
    await expect(page.getByRole("button", { name: "Issue the invoice" })).toBeVisible()
    await page.unrouteAll({ behavior: "ignoreErrors" })
  })

  test("a run goes on after a lost answer", async ({ page }) => {
    await page.goto("/")
    await page.getByRole("article", { name: "The goods come back" }).getByRole("button").click()
    await page.waitForURL(/\/run\/jp-/)
    await page.route(/\/api\/runs\/jp-[^/]+\/issue$/, lost, { times: 1 })
    await page.getByRole("button", { name: "Issue the invoice" }).click()
    await expect(page.getByRole("status").first()).toContainText("The API does not answer right now.")

    await page.getByRole("button", { name: "Issue the invoice" }).click()
    await page.route(/\/api\/runs\/jp-[^/]+$/, lost, { times: 1 })
    await page.getByRole("button", { name: /return invoice/i }).click()
    await expect(page.getByRole("status").first()).toContainText("The connection is slow or gone.")
    await expect(page.getByRole("status").first()).toContainText("Finished.")
    await page.unrouteAll({ behavior: "ignoreErrors" })
  })
})
