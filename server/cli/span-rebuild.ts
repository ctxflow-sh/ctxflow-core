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
import { rebuildBatch, rebuildState, resetRebuild } from "../trace/rebuild";
import type { TenantTx } from "../utils/tenant";

const USAGE = `span:rebuild: projects the ledger into span and its child tables.

  --environment <id>  only this environment
  --project <id>      only this project
  --all               rebuild every chain from its first event (default: chains behind their ledger head)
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

/**
 * Every chain with ledger events, across tenants. The two lister functions are the ones the
 * normalizer sweep uses (chains whose head is ahead of its cursor; chains with a cursor, any
 * adapter tag, so `''` matches them all). Chains in a failure backoff are not listed by either.
 */
async function listChains(): Promise<LedgerContext[]> {
  const [pending, known] = await Promise.all([
    db.execute<ChainRow>(
      sql`select * from ctxflow_pending_chains(${CHAIN_LIMIT})`,
    ),
    db.execute<ChainRow>(
      sql`select * from ctxflow_stale_chains(${""}, ${CHAIN_LIMIT})`,
    ),
  ]);
  const byKey = new Map<string, LedgerContext>();
  for (const r of [...pending, ...known])
    byKey.set(`${r.tenant_id}/${r.project_id}/${r.environment_id}`, {
      tenantId: r.tenant_id,
      projectId: r.project_id,
      environmentId: r.environment_id,
    });
  return [...byKey.values()]
    .filter(
      (c) =>
        (args.environment === undefined ||
          c.environmentId === args.environment) &&
        (args.project === undefined || c.projectId === args.project),
    )
    .sort((a, b) =>
      `${a.tenantId}/${a.projectId}/${a.environmentId}`.localeCompare(
        `${b.tenantId}/${b.projectId}/${b.environmentId}`,
      ),
    );
}

const label = (c: LedgerContext) =>
  `${c.tenantId}/${c.projectId}/${c.environmentId}`;

const total = { chains: 0, events: 0, spans: 0 };
const started = Date.now();

try {
  const chains = await listChains();
  console.log(
    `span:rebuild: ${chains.length} chain(s) in scope${args["dry-run"] ? " (dry run)" : ""}.`,
  );
  for (const chain of chains) {
    if (stopping) break;
    const state = await inChain(chain, (tx) => rebuildState(tx, chain));
    const behind = state.lastSeq < state.headSeq;
    if (!args.all && !behind) continue;
    const todo = args.all ? state.headSeq : state.headSeq - state.lastSeq;
    if (args["dry-run"]) {
      console.log(
        `  would rebuild ${label(chain)}: from seq ${args.all ? 0 : state.lastSeq} to ${state.headSeq} (~${todo} events)`,
      );
      total.chains += 1;
      total.events += todo;
      continue;
    }
    if (args.all) await inChain(chain, (tx) => resetRebuild(tx, chain));
    console.log(`  ${label(chain)}: ~${todo} events`);
    total.chains += 1;
    let batches = 0;
    let events = 0;
    for (;;) {
      if (stopping) break;
      const batch = await inChain(chain, (tx) =>
        rebuildBatch(tx, chain, batchSize),
      );
      if (batch === null) break;
      batches += 1;
      events += batch.events;
      total.events += batch.events;
      total.spans += batch.spans;
      if (batches % PROGRESS_EVERY === 0)
        console.log(
          `    ${label(chain)}: seq ${batch.lastSeq}, ${events} events`,
        );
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
