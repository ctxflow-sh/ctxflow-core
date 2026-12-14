import { defineTask } from "nitropack/runtime";
import { log } from "../../log";
import { sweepExpiredText } from "../../text/text.service";
import { isWorkers, runInScope } from "../../utils/request-scope";

/** Scheduled sweep (see `nitro.scheduledTasks`): deletes the text past the retention of its project. */
export default defineTask({
  meta: {
    description: "Delete span text older than the retention of its project",
  },
  async run() {
    try {
      // Own DB client on Workers (a cron invocation has no request scope).
      return { result: await runInScope(sweepExpiredText) };
    } catch (error) {
      log.error("text.sweep_failed", {}, error);
      // On Workers a rethrow reaches `waitUntil`, where the runtime prints the full database
      // message as an uncaught error; the JSON line above is the record.
      if (isWorkers()) {
        return {
          result: { tenants: 0, projects: 0, expired: 0, failed: 1 },
        };
      }
      throw error;
    }
  },
});
