import { readFile } from "node:fs/promises"
import { devices, expect } from "@playwright/test"
import { accessible, tabTo, test, visitor } from "./setup.ts"

test.describe("a German invoice", () => {
  test.use({ extraHTTPHeaders: visitor(0) })

  test("goes from draft to ZUGFeRD PDF, XRechnung, and signed webhook", async ({ page }) => {
    await page.goto("/")
    await accessible(page)
    await page.getByRole("article", { name: "Two tax rates on one invoice" }).getByRole("button").click()

    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Two tax rates on one invoice")
    await expect(page.locator('meta[name="robots"]')).toHaveAttribute("content", "noindex")
    const journal = page.getByRole("region", { name: "Journal" })
    await expect(journal).toContainText("19% of €1,200.00 is €228.00")
    await expect(journal).toContainText("7% of €111.87 is €7.83")
    await accessible(page)

    await page.getByRole("button", { name: "Issue the invoice" }).click()
    await expect(journal).toContainText(/The invoice is now number \d+/)
    await expect(page.getByRole("status").first()).toContainText("Finished.")
    // The visitor who used the keyboard is not left on a button that is gone.
    await expect(page.getByRole("status").first()).toBeFocused()

    // The PDF is on the page, and its bytes are those the API vouches for.
    await expect(page.getByText("SHA-256 matches the API's")).toBeVisible()
    const drawn = await page.locator("canvas").evaluate((c: HTMLCanvasElement) => {
      const { data } = c.getContext("2d")!.getImageData(0, 0, c.width, c.height)
      return data.filter((v, i) => i % 4 === 0 && v < 128).length
    })
    expect(drawn).toBeGreaterThan(500)

    await expect(journal).toContainText("Signature checked")
    await expect(journal).toContainText("delivered at the first attempt")
    await accessible(page)

    const [pdf, xml] = await Promise.all(
      [0, 1].map(async (i) => {
        const link = journal.getByRole("link", { name: "Download" }).nth(i)
        const response = await page.request.get((await link.getAttribute("href"))!)
        expect(response.headers()["content-disposition"]).toMatch(/^attachment; filename="\d+\.(pdf|xml)"$/)
        return response.body()
      }),
    )
    expect(pdf!.subarray(0, 5).toString()).toBe("%PDF-")
    expect(xml!.toString()).toContain("CrossIndustryInvoice")

    await page.getByRole("button", { name: "XML" }).click()
    await expect(page.getByRole("region", { name: /^XRechnung/ })).toContainText("Beratung")
  })
})

test.describe("the page in Japanese on a phone", () => {
  const { viewport, deviceScaleFactor, isMobile, hasTouch, userAgent } = devices["Pixel 7"]
  test.use({ viewport, deviceScaleFactor, isMobile, hasTouch, userAgent, extraHTTPHeaders: visitor(0) })

  test("returns goods with a return invoice, with the keyboard only", async ({ page }) => {
    await page.goto("/ja")
    await expect(page.locator("html")).toHaveAttribute("lang", "ja")
    await accessible(page)
    for (let i = 0; i < 4; i++) await tabTo(page, "下書きを作成する")
    await page.keyboard.press("Enter")

    await page.waitForURL(/\/ja\/run\/jp-/)
    await tabTo(page, "請求書を発行する")
    await page.keyboard.press("Enter")
    await expect(page.locator(":focus")).toHaveText("適格返還請求書を発行する")
    await page.keyboard.press("Enter")
    await expect(page.getByRole("status").first()).toContainText("完了しました")

    // Both documents have a PDF, and each event arrived once.
    const journal = page.getByRole("region", { name: "記録帳" })
    await expect(journal.getByRole("link", { name: "ダウンロード" })).toHaveCount(2)
    await expect(journal.getByText("署名を検証済み")).toHaveCount(3)
    await accessible(page)
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0)
  })
})

test.describe("a run", () => {
  test.use({ extraHTTPHeaders: visitor(1) })

  test("goes on after a reload and in another language", async ({ page }) => {
    await page.goto("/")
    await page.getByRole("article", { name: "One yen that matters" }).getByRole("button").click()
    await page.getByRole("button", { name: "Issue the invoice" }).click()
    await expect(page.getByText(/The invoice is now number/)).toBeVisible()
    await page.reload()
    await expect(page.getByRole("row", { name: /Rounded once per rate/ })).toContainText("¥1,564")
    await expect(page.getByRole("row", { name: /Rounded on every line/ })).toContainText("¥1,563")
    await expect(page.getByText(/^POST \/v1\/invoices\/[^/]+\/issue$/).first()).toBeAttached()

    // From here on the PDF has one byte more than the API's.
    await page.route("**/files/invoice/pdf", async (route) => {
      const response = await route.fetch()
      await route.fulfill({ response, body: Buffer.concat([await response.body(), Buffer.from("\n")]) })
    })
    await page.getByRole("link", { name: "日本語" }).click()
    await expect(page.getByRole("status").first()).toContainText("完了しました")
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("1円の差が出る端数処理")
    await expect(page.locator(".pdf")).toHaveAttribute("aria-busy", "false")
    await expect(page.locator("canvas")).toBeVisible()
    await expect(page.getByText("SHA-256")).toHaveCount(0)
  })
})

test.describe("without motion", () => {
  test.use({ contextOptions: { reducedMotion: "reduce" } })

  test("the character is there at once", async ({ page }) => {
    await page.goto("/")
    expect(await page.evaluate(() => document.getAnimations().length)).toBe(0)
  })
})

test("search engines and shared links get what they need", async ({ page }) => {
  await page.goto("/")
  await expect(page).toHaveTitle(/German and Japanese invoices/)
  await expect(page.locator('meta[name="description"]')).toHaveAttribute("content", /live API/)
  await expect(page.locator('link[hreflang="ja"]')).toHaveAttribute("href", /\/ja$/)
  const image = await page.locator('meta[property="og:image"]').getAttribute("content")
  const response = await page.request.get(new URL(image!).pathname)
  expect(response.headers()["content-type"]).toBe("image/png")
  expect((await response.body()).equals(await readFile("app/(en)/opengraph-image.png"))).toBe(true)
  expect(await (await page.request.get("/robots.txt")).text()).toContain("Disallow: /api/")
  expect(await (await page.request.get("/sitemap.xml")).text()).toContain("/ja</loc>")
})
