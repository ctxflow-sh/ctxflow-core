import { counterSnapshot, sweepPending } from "../../normalize";

/** Scheduled sweep (see `nitro.scheduledTasks`): normalizes chains with pending ledger events. */
export default defineTask({
  meta: {
    description:
      "Normalize evidence chains whose ledger is ahead of their cursor",
  },
  async run() {
    return {
      result: { ...(await sweepPending()), counters: counterSnapshot() },
    };
  },
});
