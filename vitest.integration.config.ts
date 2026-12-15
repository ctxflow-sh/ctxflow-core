import { defineConfig } from "vitest/config";

/** Integration tests: real Postgres and a real Nitro server. Run with `pnpm test:integration`. */
export default defineConfig({
  test: {
    include: ["tests/integration/**/*.test.ts"],
    globalSetup: ["tests/integration/global-setup.ts"],
    fileParallelism: false,
    testTimeout: 30_000,
    hookTimeout: 300_000,
  },
});
