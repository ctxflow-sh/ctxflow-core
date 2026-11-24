import { log } from "../../log";
import { counterSnapshot, sweepPending } from "../../normalize";

/** Scheduled sweep (see `nitro.scheduledTasks`): normalizes chains with pending ledger events. */
export default defineTask({
  meta: {
    description:
      "Normalize evidence chains whose ledger is ahead of their cursor",
  },
  async run() {
    try {
      return {
        result: { ...(await sweepPending()), counters: counterSnapshot() },
      };
    } catch (error) {
      log.error("normalize.sweep_failed", {}, error);
      throw error;
    }
  },
});
