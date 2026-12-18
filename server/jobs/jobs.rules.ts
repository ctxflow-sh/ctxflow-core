/** The background sweeps, each a Nitro task, and the least time between two runs of each. */
export const SWEEPS = [
  { name: "text:sweep", intervalSeconds: 3600 },
  { name: "purge:sweep", intervalSeconds: 3600 },
  { name: "ledger:sweep", intervalSeconds: 3600 },
  { name: "auth:sweep", intervalSeconds: 3600 },
] as const;

/** Name of a Nitro task that the activity trigger or a kick may run. */
export type SweepName = (typeof SWEEPS)[number]["name"];
