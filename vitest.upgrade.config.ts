import { defineConfig } from "vitest/config";

/**
 * Upgrade test: the previous release image upgraded to the current one on a database with data.
 * Needs Docker and `CTXFLOW_UPGRADE_TO_IMAGE`. Run with `pnpm test:upgrade`.
 */
export default defineConfig({
  test: {
    include: ["tests/upgrade/**/*.test.ts"],
    fileParallelism: false,
    // The steps depend on each other: stop at the first failure.
    bail: 1,
    testTimeout: 600_000,
    hookTimeout: 600_000,
  },
});
