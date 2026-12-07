// Rebuilds the `span` table (and its child tables) from the ledger, batch by batch. Run it when a release
// changes an adapter, or for chains that were written before `span` existed. Reads never do this work.
// Usage: pnpm span:rebuild [--environment <id>] [--project <id>] [--all] [--dry-run] [--batch-size <n>]
// Connects as the app role (CTXFLOW_DATABASE_URL), so row-level security applies to every query.
import { sql } from "drizzle-orm";
import { drizzle } from "drizzle-orm/postgres-js";
import { parseArgs } from "node:util";
import postgres from "postgres";
import * as schema from "../db/schema";
import type { LedgerContext } from "../ledger";
import { defaultRegistry } from "../normalize/runner";
import {
  markProjected,
  rebuildBatch,
  rebuildState,
  startRebuild,
  type RebuildCursor,
} from "../trace/rebuild";
import type { TenantTx } from "../utils/tenant";

const USAGE = `span:rebuild: projects the ledger into span and its child tables.

  --environment <id>  only this environment
  --project <id>      only this project
  --all               project every chain again from its first event (default: chains behind their ledger head,
                      or written by other adapter versions, or with an unfinished run)
  --dry-run           list what would be rebuilt and write nothing
  --batch-size <n>    ledger events per transaction (default 1000)`;

const { values: args } = parseArgs({
  options: {
    environment: { type: "string" },
    project: { type: "string" },
    all: { type: "boolean", default: false },
    "dry-run": { type: "boolean", default: false },
    "batch-size": { type: "string", default: "1000" },
    help: { type: "boolean", default: false },
  },
});
if (args.help) {
  console.log(USAGE);
  process.exit(0);
}
const batchSize = Number(args["batch-size"]);
if (!Number.isInteger(batchSize) || batchSize < 1 || batchSize > 10000) {
  console.error(
    "span:rebuild: --batch-size must be an integer from 1 to 10000.",
  );
  process.exit(1);
}
const url = process.env.CTXFLOW_DATABASE_URL?.trim();
if (!url) {
  console.error(
    "span:rebuild: CTXFLOW_DATABASE_URL is not set (Postgres URL of the ctxflow_app role).",
  );
  process.exit(1);
}

const client = postgres(url, { max: 2, onnotice: () => undefined });
const db = drizzle(client, { schema });

/** Upper bound of the chains listed (the lister takes a limit). */
const CHAIN_LIMIT = 1_000_000;
/** Statement timeout of one batch transaction. */
const BATCH_TIMEOUT = "60s";
/** Batches between two progress lines of one chain. */
const PROGRESS_EVERY = 20;

let stopping = false;
for (const signal of ["SIGINT", "SIGTERM"] as const)
  process.once(signal, () => {
    stopping = true;
    console.error(
      `span:rebuild: ${signal}, stopping after the current batch (run it again to continue).`,
    );
  });

/** Runs `fn` in a transaction where row-level security is set to the chain. */
function inChain<T>(
  chain: LedgerContext,
  fn: (tx: TenantTx) => Promise<T>,
): Promise<T> {
  return db.transaction(async (tx) => {
    await tx.execute(
      sql`select set_config('app.tenant_id', ${chain.tenantId}, true), set_config('app.project_id', ${chain.projectId}, true), set_config('statement_timeout', ${BATCH_TIMEOUT}, true)`,
    );
    return fn(tx);
  });
}

type ChainRow = {
  tenant_id: string;
  project_id: string;
  environment_id: string;
};

/** The chains that need a rebuild (all of them with `--all`), across tenants, in scope. */
async function listChains(tag: string): Promise<LedgerContext[]> {
  const rows = await db.execute<ChainRow>(
    sql`select * from ctxflow_span_rebuild_chains(${tag}, ${args.all === true}, ${CHAIN_LIMIT})`,
  );
  return rows
    .map((r) => ({
      tenantId: r.tenant_id,
      projectId: r.project_id,
      environmentId: r.environment_id,
    }))
    .filter(
      (c) =>
        (args.environment === undefined ||
          c.environmentId === args.environment) &&
        (args.project === undefined || c.projectId === args.project),
    );
}

const label = (c: LedgerContext) =>
  `${c.tenantId}/${c.projectId}/${c.environmentId}`;

const total = { chains: 0, events: 0, spans: 0 };
const started = Date.now();
const tag = defaultRegistry.versionTag();

/** Runs batches of one cursor until no event is left (or a stop was asked). */
async function walk(
  chain: LedgerContext,
  which: RebuildCursor,
): Promise<boolean> {
  let batches = 0;
  let events = 0;
  while (!stopping) {
    const batch = await inChain(chain, (tx) =>
      rebuildBatch(tx, chain, batchSize, which),
    );
    if (batch === null) return true;
    batches += 1;
    events += batch.events;
    total.events += batch.events;
    total.spans += batch.spans;
    if (batches % PROGRESS_EVERY === 0)
      console.log(
        `    ${label(chain)} (${which}): seq ${batch.lastSeq}, ${events} events`,
      );
  }
  return false;
}

try {
  const chains = await listChains(tag);
  console.log(
    `span:rebuild: ${chains.length} chain(s) in scope${args["dry-run"] ? " (dry run)" : ""}.`,
  );
  for (const chain of chains) {
    if (stopping) break;
    const state = await inChain(chain, (tx) => rebuildState(tx, chain));
    const behind = state.lastSeq < state.headSeq;
    const walkAfter =
      args.all === true ||
      state.rebuildSeq !== null ||
      state.projectionTag !== tag;
    // A catch-up that begins at the first event projects everything with this code.
    const coversAll = behind && state.lastSeq === 0;
    const catchUp = behind ? state.headSeq - state.lastSeq : 0;
    const from = state.rebuildSeq ?? 0;
    const again = walkAfter && !coversAll ? state.headSeq - from : 0;
    if (args["dry-run"]) {
      console.log(
        `  would rebuild ${label(chain)}: ~${catchUp} events to catch up, ~${again} to project again`,
      );
      total.chains += 1;
      total.events += catchUp + again;
      continue;
    }
    console.log(
      `  ${label(chain)}: ~${catchUp} events to catch up, ~${again} to project again`,
    );
    total.chains += 1;
    if (behind && !(await walk(chain, "last_seq"))) break;
    if (coversAll) {
      await inChain(chain, (tx) => markProjected(tx, chain, tag));
      continue;
    }
    if (walkAfter) {
      await inChain(chain, (tx) => startRebuild(tx, chain, tag));
      if (!(await walk(chain, "rebuild_seq"))) break;
    }
  }
} finally {
  await client.end();
}
const seconds = (Date.now() - started) / 1000;
const dry = args["dry-run"] === true;
const rate =
  seconds > 0 && !dry
    ? ` (${Math.round(total.events / seconds)} events/s)`
    : "";
const written = dry ? "" : `, ${total.spans} span rows written`;
console.log(
  `span:rebuild: ${dry ? "would rebuild" : "rebuilt"} ${total.chains} chain(s), ${total.events} events${written}` +
    ` in ${seconds.toFixed(1)} s${rate}.${stopping ? " Stopped early." : ""}`,
);
