import { defineNitroPlugin } from "nitropack/runtime";
import { assertAppDbRole } from "../utils/db-role";
import { isWorkers } from "../utils/request-scope";

/**
 * Refuses to start on Node when the database role is a superuser or has BYPASSRLS. Nitro does not
 * wait for an async plugin, so a refusal is printed and ends the process with code 1. On Workers
 * a plugin runs in the global scope, where DB sockets are forbidden: there
 * `server/middleware/db-role.ts` checks on the first request of the isolate.
 */
export default defineNitroPlugin(async () => {
  if (isWorkers()) return;
  try {
    await assertAppDbRole();
  } catch (error) {
    console.error(
      `[ctxflow] ${error instanceof Error ? error.message : "database role check failed"}`,
    );
    process.exit(1);
  }
});
