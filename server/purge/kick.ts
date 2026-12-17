import { runTask } from "nitropack/runtime";
import { log } from "../log";
import { background } from "../utils/request-scope";

/**
 * Workers cuts `waitUntil` work about 30 s after the response and drops its continuations, so a
 * `running` that old never settles: a new kick may start a sweep.
 */
const STALE_AFTER_MS = 30_000;
/** `Date.now()` when the kick that is running started, if any: a second kick does not start another. */
let runningSince: number | undefined;
/** A kick arrived while one was running: one more sweep follows it (never more than one queued). */
let again = false;
/** The kicked run in progress, for `whenPurgeIdle`; it covers the queued re-sweeps. */
let current: Promise<void> | undefined;

/** One sweep; a failure is logged, not thrown. */
async function sweep(): Promise<void> {
  try {
    await runTask("purge:sweep");
  } catch (error) {
    log.error("purge.kick_failed", {}, error);
  }
}

/**
 * Sweeps, then sweeps once more. Nitro's `runTask` hands back the run that is in progress when
 * there is one (the minute cron, say), and that run listed what was due before the mark: the second
 * sweep starts after it ends, so it sees the mark. A kick that arrives meanwhile queues at most one
 * further sweep.
 */
async function run(): Promise<void> {
  await sweep();
  do {
    again = false;
    await sweep();
  } while (again);
}

/**
 * Starts the `purge:sweep` task now, without waiting for the response or for the minute cron. On
 * Node the task runs in the same process; on Workers `background` hands it to `waitUntil` and the
 * request scope stays open until it settles. A failure is logged and not thrown: what was marked
 * to be purged is due, so the next cron run picks it up anyway.
 */
export function kickPurgeSweep(): void {
  if (
    runningSince !== undefined &&
    Date.now() - runningSince < STALE_AFTER_MS
  ) {
    again = true;
    return;
  }
  const startedAt = Date.now();
  runningSince = startedAt;
  again = false;
  const promise = run().finally(() => {
    // A stale run that ends late must not clear the mark of the run that replaced it.
    if (runningSince === startedAt) runningSince = undefined;
    if (current === promise) current = undefined;
  });
  current = promise;
  background(promise);
}

/** Resolves when no kicked run is in progress or queued (test-build route). */
export async function whenPurgeIdle(): Promise<void> {
  while (current !== undefined) {
    await current;
  }
}
