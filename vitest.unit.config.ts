import { defineConfig } from "vitest/config";

/** Unit tests: pure code, no database and no server. Run with `pnpm test:unit`. */
export default defineConfig({
  // The suite is empty since the usage scorer (its only unit test) was removed; keep the CI step green.
  test: { include: ["tests/unit/**/*.test.ts"], passWithNoTests: true },
});
