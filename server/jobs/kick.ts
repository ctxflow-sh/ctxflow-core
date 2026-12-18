import { runTask } from "nitropack/runtime";
import { log } from "../log";
import { background } from "../utils/request-scope";
import type { SweepName } from "./jobs.rules";

/**
 * Workers cuts `waitUntil` work about 30 s after the response and drops its continuations, so a
 * `running` that old never settles: a new kick may start a sweep.
 */
const STALE_AFTER_MS = 30_000;

/** What one task's kicks share in this process. */
interface Kick {
  /** `Date.now()` when the kick that is running started: a second kick does not start another. */
  runningSince: number;
  /** Run the task once more after the first run. */
  rerun: boolean;
  /** A kick that wants a rerun arrived while one was running: one more sweep follows (never more than one queued). */
  again: boolean;
  /** The kicked run, rerun and queued sweeps included, for `whenTaskIdle`. */
  done: Promise<void>;
}

const kicks = new Map<SweepName, Kick>();

/** One run of the task; a failure is logged, not thrown. */
async function sweep(name: SweepName): Promise<void> {
  try {
    await runTask(name);
  } catch (error) {
    log.error("jobs.kick_failed", { task: name }, error);
  }
}

/**
 * Runs the task; with `rerun`, runs it once more. Nitro's `runTask` hands back the run that is in
 * progress when there is one, and that run listed what was due before the mark: the second run
 * starts after it ends, so it sees the mark. A kick with `rerun` that arrives meanwhile queues at
 * most one further run.
 */
async function run(name: SweepName, kick: Kick): Promise<void> {
  await sweep(name);
  if (!kick.rerun && !kick.again) return;
  do {
    kick.again = false;
    await sweep(name);
  } while (kick.again);
}

/**
 * Starts a Nitro task now, without waiting for the response or for the next claimed run. On Node
 * the task runs in the same process; on Workers `background` hands it to `waitUntil` and the request
 * scope stays open until it settles. A failure is logged and not thrown: what was marked is due, so
 * the next claimed run of the task picks it up anyway. `rerun` is for a kick that follows a mark
 * the task must see (Delete now): the task runs a second time after the first.
 */
export function kickTask(name: SweepName, rerun: boolean): void {
  const running = kicks.get(name);
  if (
    running !== undefined &&
    Date.now() - running.runningSince < STALE_AFTER_MS
  ) {
    if (rerun) running.again = true;
    return;
  }
  const kick: Kick = {
    runningSince: Date.now(),
    rerun,
    again: false,
    done: Promise.resolve(),
  };
  kicks.set(name, kick);
  kick.done = run(name, kick).finally(() => {
    // A stale run that ends late must not clear the mark of the run that replaced it.
    if (kicks.get(name) === kick) kicks.delete(name);
  });
  background(kick.done);
}

/** Resolves when no kicked run of the task is in progress or queued (test-build route). */
export async function whenTaskIdle(name: SweepName): Promise<void> {
  for (let kick = kicks.get(name); kick !== undefined; kick = kicks.get(name)) {
    await kick.done;
  }
}
