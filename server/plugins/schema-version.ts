import { defineNitroPlugin } from "nitropack/runtime";
import { assertSchemaVersion } from "../utils/schema-version";
import { isWorkers } from "../utils/request-scope";

/**
 * Refuses to start on Node when the database schema is older than the build. Nitro does not wait
 * for an async plugin, so a refusal is printed and ends the process with code 1. On Workers a
 * plugin runs in the global scope, where DB sockets are forbidden: there
 * `server/middleware/schema-version.ts` checks on the first request of the isolate.
 */
export default defineNitroPlugin(async () => {
  if (isWorkers()) return;
  try {
    await assertSchemaVersion();
  } catch (error) {
    console.error(
      `[ctxflow] ${error instanceof Error ? error.message : "database schema check failed"}`,
    );
    process.exit(1);
  }
});
