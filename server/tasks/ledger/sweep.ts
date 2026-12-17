import { defineTask } from "nitropack/runtime";
import { log } from "../../log";
import { sweepLedgerRetention } from "../../retention/retention.service";
import { isWorkers, runInScope } from "../../utils/request-scope";

/** Sweep that activity starts, at most once an hour (see `server/jobs`): applies the ledger retention of each environment. */
export default defineTask({
  meta: {
    description:
      "Delete the ledger events and the span rows older than the retention of their environment",
  },
  async run() {
    try {
      // Own DB client on Workers (a task run has no request scope of its own on Workers).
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
