import { defineConfig, devices } from "@playwright/test";

/**
 * E2E tests: real Postgres, the built Nitro server and a real browser, nothing mocked.
 * Run with `pnpm test:e2e` (browsers: `pnpm exec playwright install chromium`).
 */
export default defineConfig({
  testDir: "tests/e2e",
  globalSetup: "./tests/e2e/global-setup.ts",
  fullyParallel: false,
  workers: 1,
  forbidOnly: process.env.CI !== undefined,
  retries: 0,
  timeout: 60_000,
  reporter: process.env.CI === undefined ? "list" : "github",
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
