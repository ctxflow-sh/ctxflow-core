import { fileURLToPath } from "node:url";
import { defineConfig } from "vitest/config";

/** Integration tests: real Postgres and a real Nuxt server. Run with `pnpm test:integration`. */
export default defineConfig({
  // `#shared` is the Nuxt alias of `shared/`; the rebuild code a test imports uses it.
  resolve: {
    alias: { "#shared": fileURLToPath(new URL("./shared", import.meta.url)) },
  },
  test: {
    include: ["tests/integration/**/*.test.ts"],
    globalSetup: ["tests/integration/global-setup.ts"],
    fileParallelism: false,
    testTimeout: 30_000,
    hookTimeout: 300_000,
  },
});
