import { defineNitroPlugin } from "nitropack/runtime";
import { isWorkers, runInScope } from "../utils/request-scope";

/**
 * On Workers every request runs in its own scope (DB client, auth instance) that is closed
 * through the request's `waitUntil` once the response and its background work are done. No-op
 * on Node.
 */
export default defineNitroPlugin((nitroApp) => {
  if (!isWorkers()) return;
  const localFetch = nitroApp.localFetch;
  nitroApp.localFetch = (input, init) => {
    const waitUntil = init?.context?.waitUntil;
    return runInScope(
      () => localFetch(input, init),
      typeof waitUntil === "function" ? (p) => waitUntil(p) : undefined,
    );
  };
});
