import { log } from "../../log";
import { purgeDeleted } from "../../purge/sweep";
import { isWorkers, runInScope } from "../../utils/request-scope";

/** Scheduled sweep (see `nitro.scheduledTasks`): purges what was deleted more than 7 days ago (ADR-021). */
export default defineTask({
  meta: {
    description:
      "Purge deleted environments, projects and organizations after the grace period",
  },
  async run() {
    try {
      // Own DB client on Workers (a cron invocation has no request scope).
      return { result: await runInScope(purgeDeleted) };
    } catch (error) {
      log.error("purge.sweep_run_failed", {}, error);
      // On Workers a rethrow reaches `waitUntil`, where the runtime prints the full database
      // message as an uncaught error; the JSON line above is the record.
      if (isWorkers()) {
        return {
          result: { due: 0, steps: 0, rows: 0, finished: 0, failed: 1 },
        };
      }
      throw error;
    }
  },
});
