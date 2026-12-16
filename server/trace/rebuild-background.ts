/**
 * Brings the `span` rows of the chains that a new version left behind up to date while the server
 * runs, so an upgrade needs no command. It runs `rebuildSpans` for the pending chains; when chains
 * remain (another instance has them, a chain failed, the run failed) it waits and tries again with
 * a growing pause, so an instance that lost every chain to one that is later stopped takes the
 * work over. It ends when nothing is pending or when the signal aborts. It never throws.
 */
import { log, logLine } from "../log";
import { databaseUrl } from "../utils/db";
import { isWorkers } from "../utils/request-scope";
import { upgradeMode } from "../utils/upgrade-mode";
import { pendingRebuildChains } from "./trace.repo";
import { rebuildSpans, type RebuildOptions } from "./rebuild.service";

/** Pause before the second try; it doubles after each try up to `MAX_PAUSE_MS`. */
const FIRST_PAUSE_MS = 30_000;
const MAX_PAUSE_MS = 5 * 60_000;

/** Ledger events per transaction (the default of the `span:rebuild` command). */
const BATCH_SIZE = 1000;

const OPTIONS: RebuildOptions = {
  environment: null,
  project: null,
  all: false,
  dry: false,
  batchSize: BATCH_SIZE,
};

/** Resolves after `ms`, or at once when `signal` aborts; the timer is always cleared. */
function pause(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal.aborted) return resolve();
    const done = (): void => {
      clearTimeout(timer);
      signal.removeEventListener("abort", done);
      resolve();
    };
    const timer = setTimeout(done, ms);
    signal.addEventListener("abort", done);
  });
}

/** One try: false when nothing is left to do, true when chains are still pending or the run failed. */
async function attempt(url: string, signal: AbortSignal): Promise<boolean> {
  try {
    const { pending, capped } = await pendingRebuildChains();
    if (pending === 0) return false;
    log.info("span.rebuild_started", { chains: pending, capped });
    const started = Date.now();
    const summary = await rebuildSpans(url, OPTIONS, {
      info: () => undefined,
      error: (line) => log.warn("span.rebuild_chain_failed", { detail: line }),
      signal,
    });
    log.info("span.rebuild_finished", {
      rebuilt: summary.chains,
      events: summary.events,
      failed: summary.failed,
      pending: summary.pending,
      ms: Date.now() - started,
      stopped: summary.stopped,
    });
    return summary.pending > 0 && !summary.stopped;
  } catch (error) {
    if (!signal.aborted) logLine("warn", "span.rebuild_failed", {}, error);
    return !signal.aborted;
  }
}

/** Runs until nothing is pending or `signal` aborts. Resolves when the loop has ended. */
async function runBackgroundRebuild(
  url: string,
  signal: AbortSignal,
): Promise<void> {
  let wait = FIRST_PAUSE_MS;
  while (!signal.aborted && (await attempt(url, signal))) {
    await pause(wait, signal);
    wait = Math.min(wait * 2, MAX_PAUSE_MS);
  }
}

const abort = new AbortController();
/** The loop that is alive, if any: a kick while it runs does nothing. */
let running: Promise<void> | undefined;

/**
 * Starts the loop unless one is alive, the server is shutting down, the runtime is Workers or the
 * upgrade mode is `manual`. Fire and forget: it never throws and nothing waits for it. Called at
 * start (after the schema check) and by the instance status request when it finds pending chains,
 * so the work restarts after a loop ended while an older instance kept appending.
 */
export function kickRebuild(): void {
  if (running !== undefined || abort.signal.aborted || isWorkers()) return;
  try {
    if (upgradeMode() === "manual") return;
    const url = databaseUrl();
    running = runBackgroundRebuild(url, abort.signal)
      .catch((error: unknown) =>
        logLine("warn", "span.rebuild_failed", {}, error),
      )
      .finally(() => {
        running = undefined;
      });
  } catch (error) {
    logLine("warn", "span.rebuild_not_started", {}, error);
  }
}

/** Shutdown: no loop starts after this; resolves when the one that was alive has ended. */
export async function stopBackgroundRebuild(): Promise<void> {
  abort.abort();
  await running;
}
