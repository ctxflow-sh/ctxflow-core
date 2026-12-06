import { log } from "../log";
import { background } from "../utils/request-scope";

/**
 * Starts the `purge:sweep` task now, without waiting for the response or for the minute cron. On
 * Node the task runs in the same process; on Workers `background` hands it to `waitUntil` and the
 * request scope stays open until it settles. A failure is logged and not thrown: what was marked
 * to be purged is due, so the next cron run picks it up anyway.
 */
export function kickPurgeSweep(): void {
  const run = runTask("purge:sweep").catch((error: unknown) => {
    log.error("purge.kick_failed", {}, error);
  });
  background(run);
}
