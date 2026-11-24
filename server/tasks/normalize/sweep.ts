import { log } from "../../log";
import { counterSnapshot, sweepPending } from "../../normalize";
import { runInScope } from "../../utils/request-scope";

/** Scheduled sweep (see `nitro.scheduledTasks`): normalizes chains with pending ledger events. */
export default defineTask({
  meta: {
    description:
      "Normalize evidence chains whose ledger is ahead of their cursor",
  },
  async run() {
    try {
      return {
        // Own DB client on Workers (a cron invocation has no request scope).
        result: {
          ...(await runInScope(sweepPending)),
          counters: counterSnapshot(),
        },
      };
    } catch (error) {
      log.error("normalize.sweep_failed", {}, error);
      throw error;
    }
  },
});
