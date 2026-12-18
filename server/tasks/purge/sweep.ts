import { defineTask } from "nitropack/runtime";
import { sweepErasures } from "../../erasure/erasure.service";
import { log } from "../../log";
import { purgeDeleted } from "../../purge/purge.service";
import { isWorkers, runInScope } from "../../utils/request-scope";

/** Sweep that activity starts, at most once an hour (see `server/jobs`): purges what was deleted, and erases the end-user data requested, more than 7 days ago. */
export default defineTask({
  meta: {
    description:
      "Purge deleted environments, projects and organizations, and erase end-user data, after the grace period",
  },
  async run() {
    try {
      // Own DB client on Workers (a task run has no request scope of its own on Workers).
      return {
        result: await runInScope(async () => ({
          // The erasures first: they are short and the purge may use up the budget.
          erasures: await sweepErasures(),
          ...(await purgeDeleted()),
        })),
      };
    } catch (error) {
      log.error("purge.sweep_run_failed", {}, error);
      // On Workers a rethrow reaches `waitUntil`, where the runtime prints the full database
      // message as an uncaught error; the JSON line above is the record.
      if (isWorkers()) {
        return {
          result: {
            erasures: { due: 0, steps: 0, rows: 0, finished: 0, failed: 1 },
            due: 0,
            steps: 0,
            rows: 0,
            finished: 0,
            failed: 1,
          },
        };
      }
      throw error;
    }
  },
});
