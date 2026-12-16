/**
 * Re-projects the ledger into `span` and its child tables, batch by batch (the use case behind the
 * `span:rebuild` command). It runs until no chain is pending: a chain can become pending again
 * during the run (a server of another projection version that appends to it drops its tag), so the
 * chains are listed again after each pass. Several runs can work on the same database at once: a
 * chain is taken with a compare-and-set, and a run that loses it leaves it to the winner. No process
 * state is touched here: the caller passes the options, a log and an `AbortSignal`.
 */
import { ZodError } from "zod";
import type { LedgerContext } from "../ledger";
import { PROJECTION_TAG } from "./projection-tag";
import {
  openRebuildSession,
  type RebuildCursor,
  type RebuildSeen,
  type RebuildSession,
} from "./trace.repo";

/** Upper bound of the chains listed in one pass (the lister takes a limit). */
const CHAIN_LIMIT = 1_000_000;
/** Statement timeout of one batch transaction. */
const BATCH_TIMEOUT = "60s";
/** Batches between two progress lines of one chain. */
const PROGRESS_EVERY = 20;
/**
 * Walks of one chain this run makes before it leaves it alone: the first one and, when the tag
 * changed during it, one restart. A chain that is pending again after that is being reset by something else (a server or a run of another projection
 * version, each dropping the tag of the other), and rebuilding it again would never end.
 */
const MAX_REBUILDS_PER_CHAIN = 2;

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
  /** Chains this run rebuilt to the end (dry run: chains that would be). */
  chains: number;
  events: number;
  spans: number;
  /** Chains whose last attempt failed. */
  failed: number;
  /** Chains another run took (at the start or during the walk): not a failure, not progress. */
  lost: number;
  /** Chains left alone after `MAX_REBUILDS_PER_CHAIN` rebuilds, because they were pending again. */
  unsettled: number;
  /** Chains still pending in the last listing (failed, lost, unsettled, or pending again). */
  pending: number;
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
  /** `--all`: start the re-projection whatever the cursor says. */
  force: boolean;
  /** The cursor values the plan was made from (`startRebuild` compares with them). */
  seen: RebuildSeen;
}

/** What the steps below share. */
interface Run {
  session: RebuildSession;
  options: RebuildOptions;
  hooks: RebuildHooks;
  total: { chains: number; events: number; spans: number };
  /** Chains whose last attempt failed, by key. */
  failures: Map<string, string>;
  /** Chains another run took, by key (until this run rebuilds them). */
  lost: Set<string>;
  /** Times this run rebuilt each chain to the end, by key. */
  rebuilds: Map<string, number>;
}

const label = (c: LedgerContext) =>
  `${c.tenantId}/${c.projectId}/${c.environmentId}`;

/** One line for an error: the driver's message and code, no query, no stack trace. */
export function describeError(error: unknown): string {
  if (error instanceof ZodError) {
    const [first] = error.issues;
    if (!first) return "invalid value";
    const more =
      error.issues.length > 1 ? ` (+${error.issues.length - 1} more)` : "";
    const path = first.path.length > 0 ? `${first.path.join(".")}: ` : "";
    return `${path}${first.message}${more}`;
  }
  if (!(error instanceof Error)) return String(error);
  const cause = error.cause instanceof Error ? error.cause : error;
  const code = "code" in cause ? ` (${String(cause.code)})` : "";
  return `${cause.message.split("\n")[0] || cause.name}${code}`;
}

/** A PostgreSQL error code (SQLSTATE) has five characters; a driver or network code has more. */
const SQLSTATE = /^[0-9A-Z]{5}$/;

/**
 * Whether the error comes from the driver or the network (connection refused, closed, ended, timed
 * out) and not from the database: any error with a `code` that is not a SQLSTATE. It says nothing
 * about one chain (every other chain would fail the same way), so it aborts the run.
 */
function isDriverError(error: unknown): boolean {
  if (!(error instanceof Error)) return false;
  const cause = error.cause instanceof Error ? error.cause : error;
  return (
    "code" in cause &&
    typeof cause.code === "string" &&
    !SQLSTATE.test(cause.code)
  );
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
  // A cursor whose tag is not ours starts from zero: `startRebuild` resets it.
  const from =
    state.projectionTag === PROJECTION_TAG ? (state.rebuildSeq ?? 0) : 0;
  const toProject = again ? state.headSeq - from : 0;
  run.hooks.info(
    `  ${run.options.dry ? "would rebuild " : ""}${label(chain)}: ~${toCatchUp} events to catch up, ~${toProject} to project again`,
  );
  if (run.options.dry) run.total.events += toCatchUp + toProject;
  const { projectionTag, rebuildSeq } = state;
  return {
    chain,
    behind,
    coversAll,
    again,
    force: all,
    seen: { projectionTag, rebuildSeq },
  };
}

/** How a walk of one chain ended. */
type Walked = "done" | "lost" | "reset" | "stopped";

/** Runs batches of one cursor until its walk is over. */
async function walk(
  run: Run,
  chain: LedgerContext,
  which: RebuildCursor,
): Promise<Walked> {
  let batches = 0;
  let events = 0;
  while (!stopping(run)) {
    const batch = await run.session.batch(
      chain,
      run.options.batchSize,
      which,
      PROJECTION_TAG,
    );
    if (typeof batch === "string") return batch;
    batches += 1;
    events += batch.events;
    run.total.events += batch.events;
    run.total.spans += batch.spans;
    if (batches % PROGRESS_EVERY === 0)
      run.hooks.info(
        `    ${label(chain)} (${which}): seq ${batch.lastSeq}, ${events} events`,
      );
  }
  return "stopped";
}

/**
 * Records the failure of a chain and goes on with the others. An error of the driver or the
 * network (`isDriverError`) is thrown and ends the run.
 */
function fail(run: Run, chain: LedgerContext, error: unknown): void {
  if (isDriverError(error)) throw error;
  const message = describeError(error);
  run.failures.set(label(chain), message);
  run.hooks.error(`${label(chain)}: ${message}`);
}

/** Records that another run has the chain. */
function lose(run: Run, chain: LedgerContext): void {
  if (run.lost.has(label(chain))) return;
  run.lost.add(label(chain));
  run.hooks.info(
    `  ${label(chain)}: handled by another run, left to it (not a failure).`,
  );
}

/** Reads the state of each chain; the chains with nothing to do, or that fail, are left out. */
async function planAll(
  run: Run,
  chains: LedgerContext[],
  all: boolean,
): Promise<Plan[]> {
  const plans: Plan[] = [];
  for (const chain of chains) {
    if (stopping(run)) break;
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
 * it) continues the work of the chains it did not reach instead of starting again. A chain whose
 * cursor changed since the plan is left to the run that changed it.
 */
async function markAll(run: Run, plans: Plan[]): Promise<Plan[]> {
  const marked: Plan[] = [];
  for (const p of plans) {
    if (stopping(run)) break;
    try {
      await run.session.ensureCursor(p.chain);
      if (p.coversAll) await run.session.markProjected(p.chain, PROJECTION_TAG);
      else if (
        p.again &&
        !(await run.session.startRebuild(
          p.chain,
          PROJECTION_TAG,
          p.force ? null : p.seen,
        ))
      ) {
        lose(run, p.chain);
        continue;
      }
      marked.push(p);
    } catch (error) {
      fail(run, p.chain, error);
    }
  }
  return marked;
}

/** Walks the cursors of one chain: how it ended (the first walk that does not end `done` ends it). */
async function walkChain(run: Run, p: Plan): Promise<Walked> {
  if (p.behind) {
    const ended = await walk(run, p.chain, "last_seq");
    if (ended !== "done") return ended;
  }
  return p.again ? walk(run, p.chain, "rebuild_seq") : "done";
}

/** Counts one more rebuild of a chain (a finished walk, or a reset that starts it again). */
function countRebuild(run: Run, chain: LedgerContext): number {
  const times = (run.rebuilds.get(label(chain)) ?? 0) + 1;
  run.rebuilds.set(label(chain), times);
  return times;
}

/** How this run left one chain. */
type Left = "rebuilt" | "lost" | "unsettled" | "stopped";

/**
 * Walks one chain. When the projection of the chain was invalidated during the walk (its tag is
 * not ours: an append of another version), it plans and starts the chain again, until
 * `MAX_REBUILDS_PER_CHAIN` walks are made; then it leaves the chain `unsettled`.
 */
async function rebuildChain(run: Run, first: Plan): Promise<Left> {
  let plan = first;
  for (;;) {
    const ended = await walkChain(run, plan);
    if (ended === "stopped" || ended === "lost") return ended;
    if (ended === "done") {
      countRebuild(run, plan.chain);
      return "rebuilt";
    }
    if (countRebuild(run, plan.chain) >= MAX_REBUILDS_PER_CHAIN)
      return "unsettled";
    run.hooks.info(
      `  ${label(plan.chain)}: the projection tag changed during the rebuild; starting the chain again.`,
    );
    const next = await planChain(run, plan.chain, false);
    const [started] = next ? await markAll(run, [next]) : [];
    if (!started) return "lost";
    plan = started;
  }
}

/** Walks the marked chains; returns how many this run rebuilt to the end (a stop ends it early). */
async function walkAll(run: Run, plans: Plan[]): Promise<number> {
  let rebuilt = 0;
  for (const p of plans) {
    if (stopping(run)) break;
    try {
      const left = await rebuildChain(run, p);
      if (left === "stopped") break;
      if (left === "lost") lose(run, p.chain);
      if (left !== "rebuilt") continue;
      run.failures.delete(label(p.chain));
      run.lost.delete(label(p.chain));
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

const settled = (run: Run, c: LedgerContext) =>
  (run.rebuilds.get(label(c)) ?? 0) >= MAX_REBUILDS_PER_CHAIN;

/**
 * The listed chains this run works on in the next pass: all but the ones it rebuilt
 * `MAX_REBUILDS_PER_CHAIN` times already (those are said once and left alone). A chain another run
 * took is listed again too: `startRebuild` resumes a walk that is running (it never starts it from
 * zero again), and a chain whose tag was dropped meanwhile is started.
 */
function workable(
  run: Run,
  chains: LedgerContext[],
  said: Set<string>,
): LedgerContext[] {
  const work: LedgerContext[] = [];
  for (const c of chains) {
    if (!settled(run, c)) work.push(c);
    else if (!said.has(label(c))) {
      said.add(label(c));
      run.hooks.info(
        `  ${label(c)}: rebuilt ${MAX_REBUILDS_PER_CHAIN} times and pending again; something else resets it (a server or a run of another version). Left alone.`,
      );
    }
  }
  return work;
}

/**
 * Re-projects the pending chains (all chains in the first pass with `all`), listing again after
 * each pass while this run made progress (rebuilt at least one chain). It ends when nothing is
 * pending, when a pass rebuilds nothing (every chain failed, or another run has them), or when
 * `signal` aborts. A chain that fails does not stop the others (`failed`); a chain another run
 * took is left to it (`lost`); a chain that keeps coming back is left alone (`unsettled`). `pending`
 * is the count of chains still pending in a last listing, so a caller can come back later. Throws
 * when the database cannot be listed or reached. Connects with `url` (the app role: row-level
 * security applies). Safe to run in several processes at once.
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
    lost: new Set(),
    rebuilds: new Map(),
  };
  let passes = 0;
  const said = new Set<string>();
  try {
    let all = options.all;
    for (;;) {
      const listed = await session.chains(
        PROJECTION_TAG,
        all,
        options.project,
        options.environment,
        CHAIN_LIMIT,
      );
      const chains = workable(run, listed, said);
      if (chains.length === 0) {
        if (passes === 0) hooks.info("span:rebuild: 0 chain(s) in scope.");
        break;
      }
      passes += 1;
      announce(run, passes, chains.length);
      const rebuilt = await pass(run, chains, all);
      all = false;
      if (options.dry || stopping(run) || rebuilt === 0) break;
    }
    // A last listing: what is still pending (a dry run lists what it listed, so it says the same).
    const left = await session.chains(
      PROJECTION_TAG,
      options.dry && options.all,
      options.project,
      options.environment,
      CHAIN_LIMIT,
    );
    return {
      ...run.total,
      failed: run.failures.size,
      lost: run.lost.size,
      unsettled: left.filter((c) => settled(run, c)).length,
      pending: left.length,
      passes,
      stopped: stopping(run),
    };
  } finally {
    await session.close();
  }
}
