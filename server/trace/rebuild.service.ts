/**
 * Re-projects the ledger into `span` and its child tables, batch by batch (the use case behind the
 * `span:rebuild` command). It runs until no chain is pending: a chain can become pending again
 * during the run (a server of another projection version that appends to it drops its tag), so the
 * chains are listed again after each pass. No process state is touched here: the caller passes the
 * options, a log and an `AbortSignal`.
 */
import type { LedgerContext } from "../ledger";
import { PROJECTION_TAG } from "./projection-tag";
import {
  openRebuildSession,
  type RebuildCursor,
  type RebuildSession,
} from "./trace.repo";

/** Upper bound of the chains listed in one pass (the lister takes a limit). */
const CHAIN_LIMIT = 1_000_000;
/** Statement timeout of one batch transaction. */
const BATCH_TIMEOUT = "60s";
/** Batches between two progress lines of one chain. */
const PROGRESS_EVERY = 20;

export interface RebuildOptions {
  /** Only this environment (null: all). */
  environment: string | null;
  /** Only this project (null: all). */
  project: string | null;
  /** Project every chain again from its first event, once (the later passes list only pending chains). */
  all: boolean;
  /** List what would be rebuilt, write nothing, do not loop. */
  dry: boolean;
  /** Ledger events per transaction. */
  batchSize: number;
}

export interface RebuildHooks {
  /** Progress lines. */
  info: (line: string) => void;
  /** Errors of a chain (the run goes on with the other chains). */
  error: (line: string) => void;
  /** Stops the run after the current batch. */
  signal?: AbortSignal;
}

export interface RebuildSummary {
  /** Chains rebuilt (dry run: chains that would be). */
  chains: number;
  events: number;
  spans: number;
  /** Chains whose last attempt failed. */
  failed: number;
  /** Listing passes made. */
  passes: number;
  /** The run was stopped by the signal. */
  stopped: boolean;
}

/** What to do for one chain. */
interface Plan {
  chain: LedgerContext;
  behind: boolean;
  /** A catch-up from the first event writes everything with this code. */
  coversAll: boolean;
  /** A separate re-projection follows the catch-up. */
  again: boolean;
}

/** What the steps below share. */
interface Run {
  session: RebuildSession;
  options: RebuildOptions;
  hooks: RebuildHooks;
  total: { chains: number; events: number; spans: number };
  /** Chains whose last attempt failed, by key. */
  failures: Map<string, string>;
}

const label = (c: LedgerContext) =>
  `${c.tenantId}/${c.projectId}/${c.environmentId}`;

/** One line for an error: the driver's message and code, no query, no stack trace. */
export function describeError(error: unknown): string {
  if (!(error instanceof Error)) return String(error);
  const cause = error.cause instanceof Error ? error.cause : error;
  const code = "code" in cause ? ` (${String(cause.code)})` : "";
  return `${cause.message.split("\n")[0]}${code}`;
}

const stopping = (run: Run) => run.hooks.signal?.aborted === true;

/** Reads the state of a chain and decides what the run does for it (null: nothing). */
async function planChain(
  run: Run,
  chain: LedgerContext,
  all: boolean,
): Promise<Plan | null> {
  const state = await run.session.state(chain);
  const behind = state.lastSeq < state.headSeq;
  const coversAll = behind && state.lastSeq === 0;
  const again =
    !coversAll &&
    (all ||
      state.rebuildSeq !== null ||
      state.projectionTag !== PROJECTION_TAG);
  if (!behind && !again) return null;
  const toCatchUp = behind ? state.headSeq - state.lastSeq : 0;
  const toProject = again ? state.headSeq - (state.rebuildSeq ?? 0) : 0;
  run.hooks.info(
    `  ${run.options.dry ? "would rebuild " : ""}${label(chain)}: ~${toCatchUp} events to catch up, ~${toProject} to project again`,
  );
  if (run.options.dry) run.total.events += toCatchUp + toProject;
  return { chain, behind, coversAll, again };
}

/** Runs batches of one cursor until its walk is over (or a stop was asked: then `false`). */
async function walk(
  run: Run,
  chain: LedgerContext,
  which: RebuildCursor,
): Promise<boolean> {
  let batches = 0;
  let events = 0;
  while (!stopping(run)) {
    const batch = await run.session.batch(
      chain,
      run.options.batchSize,
      which,
      PROJECTION_TAG,
    );
    if (batch === null) return true;
    batches += 1;
    events += batch.events;
    run.total.events += batch.events;
    run.total.spans += batch.spans;
    if (batches % PROGRESS_EVERY === 0)
      run.hooks.info(
        `    ${label(chain)} (${which}): seq ${batch.lastSeq}, ${events} events`,
      );
  }
  return false;
}

/** Records the failure of a chain and goes on with the others. */
function fail(run: Run, chain: LedgerContext, error: unknown): void {
  const message = describeError(error);
  run.failures.set(label(chain), message);
  run.hooks.error(`${label(chain)}: ${message}`);
}

/** Reads the state of each chain; the chains with nothing to do, or that fail, are left out. */
async function planAll(
  run: Run,
  chains: LedgerContext[],
  all: boolean,
): Promise<Plan[]> {
  const plans: Plan[] = [];
  for (const chain of chains) {
    try {
      const plan = await planChain(run, chain, all);
      if (plan) plans.push(plan);
    } catch (error) {
      fail(run, chain, error);
    }
  }
  return plans;
}

/**
 * Marks every chain before the first one is walked, so an interrupted run (or a default run after
 * it) continues the work of the chains it did not reach instead of starting again.
 */
async function markAll(run: Run, plans: Plan[]): Promise<Plan[]> {
  const marked: Plan[] = [];
  for (const p of plans) {
    try {
      await run.session.ensureCursor(p.chain);
      if (p.coversAll) await run.session.markProjected(p.chain, PROJECTION_TAG);
      else if (p.again) await run.session.startRebuild(p.chain, PROJECTION_TAG);
      marked.push(p);
    } catch (error) {
      fail(run, p.chain, error);
    }
  }
  return marked;
}

/** Walks the marked chains; returns how many it finished (a stop ends it early). */
async function walkAll(run: Run, plans: Plan[]): Promise<number> {
  let rebuilt = 0;
  for (const p of plans) {
    try {
      if (p.behind && !(await walk(run, p.chain, "last_seq"))) break;
      if (p.again && !(await walk(run, p.chain, "rebuild_seq"))) break;
      run.failures.delete(label(p.chain));
      rebuilt += 1;
    } catch (error) {
      fail(run, p.chain, error);
    }
  }
  return rebuilt;
}

/** One pass over the listed chains. Returns how many chains it rebuilt (a dry run: 0). */
async function pass(
  run: Run,
  chains: LedgerContext[],
  all: boolean,
): Promise<number> {
  const plans = await planAll(run, chains, all);
  if (run.options.dry) {
    run.total.chains += plans.length;
    return 0;
  }
  const rebuilt = await walkAll(run, await markAll(run, plans));
  run.total.chains += rebuilt;
  return rebuilt;
}

/** The first listing says how many chains are in scope; a later one, how many became pending again. */
function announce(run: Run, passes: number, count: number): void {
  if (passes > 1) {
    run.hooks.info(`span:rebuild: pass ${passes}: ${count} chain(s) pending.`);
    return;
  }
  const dry = run.options.dry ? " (dry run)" : "";
  run.hooks.info(`span:rebuild: ${count} chain(s) in scope${dry}.`);
}

/**
 * Re-projects the pending chains (all chains in the first pass with `all`), listing again after
 * each pass until none is pending. It ends when no chain is pending, when a pass rebuilds nothing
 * (every listed chain failed, or the same ones remain), or when `signal` aborts. A chain that fails
 * does not stop the others; it is counted in `failed`. Throws only when the database cannot be
 * listed or reached. Connects with `url` (the app role: row-level security applies).
 */
export async function rebuildSpans(
  url: string,
  options: RebuildOptions,
  hooks: RebuildHooks,
): Promise<RebuildSummary> {
  const session = openRebuildSession(url, BATCH_TIMEOUT);
  const run: Run = {
    session,
    options,
    hooks,
    total: { chains: 0, events: 0, spans: 0 },
    failures: new Map(),
  };
  let passes = 0;
  let lastKeys = "";
  try {
    let all = options.all;
    for (;;) {
      const chains = await session.chains(
        PROJECTION_TAG,
        all,
        options.project,
        options.environment,
        CHAIN_LIMIT,
      );
      if (chains.length === 0) {
        if (passes === 0) hooks.info("span:rebuild: 0 chain(s) in scope.");
        break;
      }
      passes += 1;
      announce(run, passes, chains.length);
      const eventsBefore = run.total.events;
      const rebuilt = await pass(run, chains, all);
      all = false;
      if (options.dry || stopping(run) || rebuilt === 0) break;
      // The same chains listed again and no event written: they would stay pending forever.
      const keys = chains.map(label).join("\n");
      if (keys === lastKeys && run.total.events === eventsBefore) break;
      lastKeys = keys;
    }
  } finally {
    await session.close();
  }
  return {
    ...run.total,
    failed: run.failures.size,
    passes,
    stopped: stopping(run),
  };
}
