import { defineConfig } from "vitest/config";

/** Unit tests: pure code, no database and no server. Run with `pnpm test:unit`. */
export default defineConfig({
  test: { include: ["tests/unit/**/*.test.ts"] },
});
