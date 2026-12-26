import { defineConfig, devices } from "@playwright/test"

// Runs the built page against the real API with a local database:
//   npm run build && TEST_DATABASE_URL=... npm run e2e
export default defineConfig({
  testDir: "e2e",
  fullyParallel: true,
  // The API renders PDFs on the same machine. More browsers than this starve it.
  workers: process.env.CI ? 2 : 4,
  forbidOnly: !!process.env.CI,
  timeout: 45_000,
  expect: { timeout: 20_000 },
  reporter: process.env.CI ? "github" : "list",
  use: { ...devices["Desktop Chrome"], baseURL: "http://127.0.0.1:3100", trace: "retain-on-failure" },
  webServer: { command: "bash scripts/local.sh start", url: "http://127.0.0.1:3100", timeout: 120_000, stdout: "pipe" },
})
