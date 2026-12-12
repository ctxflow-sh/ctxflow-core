// Rebuilds the `span` table (and its child tables) from the ledger, batch by batch. Run it when a release
// changes the projection (`PROJECTION_TAG`), or for chains that were written before `span` existed. Reads never do this work.
// Usage: pnpm span:rebuild [--environment <id>] [--project <id>] [--all] [--dry-run] [--batch-size <n>]
// Connects as the app role (CTXFLOW_DATABASE_URL), so row-level security applies to every query.
import { sql } from "drizzle-orm";
import { drizzle } from "drizzle-orm/postgres-js";
import { parseArgs } from "node:util";
import postgres from "postgres";
import * as schema from "../db/schema";
import type { LedgerContext } from "../ledger";
import { PROJECTION_TAG } from "../trace/projection-tag";
import {
  ensureCursor,
  markProjected,
  rebuildBatch,
  rebuildState,
  startRebuild,
  type RebuildCursor,
} from "../trace/rebuild";
import type { TenantTx } from "../utils/tenant";

const USAGE = `usage: pnpm span:rebuild [options]
  projects the ledger into span and its child tables.

  --environment <id>  only this environment
  --project <id>      only this project
  --all               project every chain again from its first event (default: chains behind their ledger head,
                      or written by another projection version, or with an unfinished run)
  --dry-run           list what would be rebuilt and write nothing
  --batch-size <n>    ledger events per transaction (default 1000)`;

/** Upper bound of the chains listed (the lister takes a limit). */
const CHAIN_LIMIT = 1_000_000;
/** Statement timeout of one batch transaction. */
const BATCH_TIMEOUT = "60s";
/** Batches between two progress lines of one chain. */
const PROGRESS_EVERY = 20;
/** Exit code of a run stopped by a signal (128 + SIGINT). */
const EXIT_SIGNAL = 130;

type ChainRow = {
  tenant_id: string;
  project_id: string;
  environment_id: string;
};

const label = (c: LedgerContext) =>
  `${c.tenantId}/${c.projectId}/${c.environmentId}`;

/** One line for an error that reaches the command line: the driver's message and code, no query, no stack trace. */
function describe(error: unknown): string {
  if (!(error instanceof Error)) return String(error);
  const cause = error.cause instanceof Error ? error.cause : error;
  const code = "code" in cause ? ` (${String(cause.code)})` : "";
  return `${cause.message.split("\n")[0]}${code}`;
}

/** What the run needs from the command line and the database, passed to the steps below. */
interface Run {
  inChain: <T>(
    chain: LedgerContext,
    fn: (tx: TenantTx) => Promise<T>,
  ) => Promise<T>;
  tag: string;
  batchSize: number;
  all: boolean;
  dry: boolean;
  stopping: () => boolean;
  total: { chains: number; events: number; spans: number };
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

/** Reads the state of each chain and prints (and counts) what the run would do for it. */
async function planChains(run: Run, chains: LedgerContext[]): Promise<Plan[]> {
  const plans: Plan[] = [];
  for (const chain of chains) {
    const state = await run.inChain(chain, (tx) => rebuildState(tx, chain));
    const behind = state.lastSeq < state.headSeq;
    const coversAll = behind && state.lastSeq === 0;
    const again =
      !coversAll &&
      (run.all || state.rebuildSeq !== null || state.projectionTag !== run.tag);
    if (!behind && !again) continue;
    plans.push({ chain, behind, coversAll, again });
    const toCatchUp = behind ? state.headSeq - state.lastSeq : 0;
    const toProject = again ? state.headSeq - (state.rebuildSeq ?? 0) : 0;
    console.log(
      `  ${run.dry ? "would rebuild " : ""}${label(chain)}: ~${toCatchUp} events to catch up, ~${toProject} to project again`,
    );
    run.total.chains += 1;
    if (run.dry) run.total.events += toCatchUp + toProject;
  }
  return plans;
}

/** Runs batches of one cursor until its walk is over (or a stop was asked: then `false`). */
async function walk(
  run: Run,
  chain: LedgerContext,
  which: RebuildCursor,
): Promise<boolean> {
  let batches = 0;
  let events = 0;
  while (!run.stopping()) {
    const batch = await run.inChain(chain, (tx) =>
      rebuildBatch(tx, chain, run.batchSize, which, run.tag),
    );
    if (batch === null) return true;
    batches += 1;
    events += batch.events;
    run.total.events += batch.events;
    run.total.spans += batch.spans;
    if (batches % PROGRESS_EVERY === 0)
      console.log(
        `    ${label(chain)} (${which}): seq ${batch.lastSeq}, ${events} events`,
      );
  }
  return false;
}

/**
 * Marks every chain first, so an interrupted run (or a default run after it) continues the work of
 * the chains it did not reach instead of starting again; then walks them.
 */
async function execute(run: Run, plans: Plan[]): Promise<void> {
  for (const p of plans) {
    await run.inChain(p.chain, (tx) => ensureCursor(tx, p.chain));
    if (p.coversAll)
      await run.inChain(p.chain, (tx) => markProjected(tx, p.chain, run.tag));
    else if (p.again)
      await run.inChain(p.chain, (tx) => startRebuild(tx, p.chain, run.tag));
  }
  for (const p of plans) {
    if (p.behind && !(await walk(run, p.chain, "last_seq"))) return;
    if (p.again && !(await walk(run, p.chain, "rebuild_seq"))) return;
  }
}

/** Parses the command line; `string` is the message of a bad one. */
function parse(): { help: boolean; options: Options } | string {
  let values;
  try {
    values = parseArgs({
      options: {
        environment: { type: "string" },
        project: { type: "string" },
        all: { type: "boolean", default: false },
        "dry-run": { type: "boolean", default: false },
        "batch-size": { type: "string", default: "1000" },
        help: { type: "boolean", default: false },
      },
    }).values;
  } catch (error) {
    return describe(error);
  }
  const batchSize = Number(values["batch-size"]);
  if (!Number.isInteger(batchSize) || batchSize < 1 || batchSize > 10000)
    return "--batch-size must be an integer from 1 to 10000.";
  return {
    help: values.help === true,
    options: {
      environment: values.environment ?? null,
      project: values.project ?? null,
      all: values.all === true,
      dry: values["dry-run"] === true,
      batchSize,
    },
  };
}

interface Options {
  environment: string | null;
  project: string | null;
  all: boolean;
  dry: boolean;
  batchSize: number;
}

async function main(): Promise<number> {
  const parsed = parse();
  if (typeof parsed === "string") {
    console.error(`span:rebuild: ${parsed}\n${USAGE}`);
    return 1;
  }
  if (parsed.help) {
    console.log(USAGE);
    return 0;
  }
  const { options } = parsed;
  const url = process.env.CTXFLOW_DATABASE_URL?.trim();
  if (!url) {
    console.error(
      "span:rebuild: CTXFLOW_DATABASE_URL is not set (Postgres URL of the ctxflow_app role).",
    );
    return 1;
  }
  let stopping = false;
  for (const signal of ["SIGINT", "SIGTERM"] as const)
    process.once(signal, () => {
      stopping = true;
      console.error(
        `span:rebuild: ${signal}, stopping after the current batch (run it again to continue).`,
      );
    });
  const client = postgres(url, { max: 2, onnotice: () => undefined });
  const db = drizzle(client, { schema });
  const run: Run = {
    // Runs `fn` in a transaction where row-level security is set to the chain.
    inChain: (chain, fn) =>
      db.transaction(async (tx) => {
        await tx.execute(
          sql`select set_config('app.tenant_id', ${chain.tenantId}, true), set_config('app.project_id', ${chain.projectId}, true), set_config('statement_timeout', ${BATCH_TIMEOUT}, true)`,
        );
        return fn(tx);
      }),
    tag: PROJECTION_TAG,
    batchSize: options.batchSize,
    all: options.all,
    dry: options.dry,
    stopping: () => stopping,
    total: { chains: 0, events: 0, spans: 0 },
  };
  const started = Date.now();
  try {
    const rows = await db.execute<ChainRow>(
      sql`select * from ctxflow_span_rebuild_chains(${run.tag}, ${run.all}, ${options.project}, ${options.environment}, ${CHAIN_LIMIT})`,
    );
    const chains = rows.map((r) => ({
      tenantId: r.tenant_id,
      projectId: r.project_id,
      environmentId: r.environment_id,
    }));
    console.log(
      `span:rebuild: ${chains.length} chain(s) in scope${run.dry ? " (dry run)" : ""}.`,
    );
    const plans = await planChains(run, chains);
    if (!run.dry) await execute(run, plans);
  } catch (error) {
    console.error(`span:rebuild: ${describe(error)}`);
    return 1;
  } finally {
    await client.end();
  }
  const { total, dry } = run;
  const seconds = (Date.now() - started) / 1000;
  const rate =
    seconds > 0 && !dry
      ? ` (${Math.round(total.events / seconds)} events/s)`
      : "";
  const written = dry ? "" : `, ${total.spans} span rows written`;
  console.log(
    `span:rebuild: ${dry ? "would rebuild" : "rebuilt"} ${total.chains} chain(s), ${total.events} events${written}` +
      ` in ${seconds.toFixed(1)} s${rate}.${stopping ? " Stopped early." : ""}`,
  );
  return stopping ? EXIT_SIGNAL : 0;
}

process.exitCode = await main();
