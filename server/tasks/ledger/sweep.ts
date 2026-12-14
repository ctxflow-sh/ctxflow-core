import { defineTask } from "nitropack/runtime";
import { log } from "../../log";
import { sweepLedgerRetention } from "../../retention/retention.service";
import { isWorkers, runInScope } from "../../utils/request-scope";

/** Scheduled sweep (see `nitro.scheduledTasks`): applies the ledger retention of each environment. */
export default defineTask({
  meta: {
    description:
      "Delete the ledger events and the span rows older than the retention of their environment",
  },
  async run() {
    try {
      // Own DB client on Workers (a cron invocation has no request scope).
      return { result: await runInScope(sweepLedgerRetention) };
    } catch (error) {
      log.error("ledger.sweep_failed", {}, error);
      // See `text:sweep`: on Workers a rethrow would print the database message.
      if (isWorkers()) {
        return {
          result: { tenants: 0, environments: 0, trimmed: 0, failed: 1 },
        };
      }
      throw error;
    }
  },
});
