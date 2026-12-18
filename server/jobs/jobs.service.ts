import { log } from "../log";
import { background } from "../utils/request-scope";
import { kickTask } from "./kick";
import { claimDue } from "./jobs.repo";
import { SWEEPS } from "./jobs.rules";

/** Claims the sweeps that are due and runs each one claimed. A failure is logged, not thrown. */
async function claimAndRun(): Promise<void> {
  try {
    const claimed = new Set(await claimDue(SWEEPS));
    for (const { name } of SWEEPS) {
      if (claimed.has(name)) kickTask(name, false);
    }
  } catch (error) {
    log.error("jobs.claim_failed", {}, error);
  }
}

/** Off the response path, claims the sweeps that are due and runs them. */
export function kickDue(): void {
  background(claimAndRun());
}
