import { listBlockedChains } from "../../normalize";

/** Manual task: chains the normalizer is failing on or has skipped events of (keys and counters only). */
export default defineTask({
  meta: {
    description: "List normalizer chains with failures or skipped events",
  },
  async run() {
    return { result: { chains: await listBlockedChains() } };
  },
});
