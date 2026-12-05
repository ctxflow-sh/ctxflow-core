import { log } from "../../log";
import { syncLicense } from "../../license/lifecycle";
import { isWorkers, runInScope } from "../../utils/request-scope";

/**
 * Scheduled license cycle (see `nitro.scheduledTasks`): activates from `CTXFLOW_LICENSE_KEY` when
 * the instance has no valid cert, and renews the cert 7 days after the last renewal. A failure is
 * retried after an hour and never deletes a valid cert.
 */
export default defineTask({
  meta: {
    description:
      "Renew the license cert when due (and activate from the env key)",
  },
  async run() {
    try {
      // Own DB client on Workers (a cron invocation has no request scope).
      const result = await runInScope(() => syncLicense(useDb()));
      return {
        result: result.ok ? { ran: result.ran } : { failed: result.reason },
      };
    } catch (error) {
      log.error("license.renew_failed", {}, error);
      if (isWorkers()) return { result: { failed: "unreachable" as const } };
      throw error;
    }
  },
});
