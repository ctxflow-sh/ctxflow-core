/**
 * Normalizer (M06 T2): turns the evidence ledger into canonical entities. Runs after every
 * append (`requestNormalize`, not awaited by the OTLP response) and from a periodic sweep
 * (`server/tasks/normalize/sweep.ts`) that picks up whatever is pending. No bus: Postgres only
 * (ADR-007); the cursor row per chain is the queue.
 */
import { sql } from "drizzle-orm";
import type { LedgerContext } from "../ledger";
import { describeError } from "../utils/db-errors";
import { useDb } from "../utils/db";
import {
  background,
  deadlineReached,
  perRequest,
} from "../utils/request-scope";
import { Semaphore } from "./limit";
import { count, logEvent } from "./metrics";
import { defaultRegistry, normalizeChain } from "./runner";

export {
  defaultRegistry,
  normalizeChain,
  type NormalizeOptions,
  type NormalizeResult,
} from "./runner";
export { AdapterRegistry, detectDialects } from "./registry";
export { counterSnapshot } from "./metrics";
export { resetNormalization } from "./reset";
export { verifySignals } from "./verify";
export { listBlockedChains, type BlockedChain } from "./blocked";
export type { Adapter, AdapterInput, Entities } from "./types";

/**
 * Background normalizations of this process that run at once (hook and sweep together): each
 * holds a pooled connection for its batch, and `/v1/traces` needs the rest of the pool.
 */
const BACKGROUND_CONCURRENCY = 2;
/** Chains the sweep takes per run. */
const SWEEP_LIMIT = 200;

const chainId = (c: LedgerContext) =>
  `${c.tenantId}/${c.projectId}/${c.environmentId}`;

/**
 * In-process scheduling state: `limit` caps the concurrent runs and `running` holds the chains
 * being normalized (`true` means an append arrived meanwhile). One per process on Node. On
 * Workers it is per request: the runtime may cancel background work without running `finally`,
 * which would leave a shared entry or permit stuck for the life of the isolate. Across requests
 * the cursor lock (`SKIP LOCKED`) and the minute sweep keep chains serialized.
 */
const scheduling = perRequest(() => ({
  limit: new Semaphore(BACKGROUND_CONCURRENCY),
  running: new Map<string, boolean>(),
}));

/**
 * Starts (or marks for a rerun) the background run of a chain. Resolves after its first
 * `normalizeChain` call, rejects if that one fails; the run goes on in the background while the
 * chain has `more` backlog or an append arrived meanwhile (the `running` flag). Every trigger of
 * this process (hook and sweep) goes through here, so one that finds the chain busy, or locked
 * by a run that may have read the head already, is not lost: the run repeats.
 */
function schedule(chain: LedgerContext): Promise<void> {
  const id = chainId(chain);
  const { limit, running } = scheduling();
  if (running.has(id)) {
    running.set(id, true);
    return Promise.resolve();
  }
  running.set(id, false);
  return new Promise<void>((resolve, reject) => {
    const run = (async () => {
      let first = true;
      try {
        let more = false;
        do {
          running.set(id, false);
          // One slot per call (a capped number of batches): a chain with a long backlog queues
          // again behind the others instead of holding the slot.
          more = (await limit.run(() => normalizeChain(chain))).more;
          if (first) {
            first = false;
            resolve();
          }
          // On Workers a spent budget leaves the rest of the backlog to the next sweep.
        } while ((more || running.get(id) === true) && !deadlineReached());
      } catch (error) {
        // Already logged and stored on the cursor by `normalizeChain`.
        if (first) reject(error);
      } finally {
        running.delete(id);
      }
    })();
    // On Workers the whole run, not only its first batch, must outlive the response.
    background(run);
  });
}

/**
 * Hook after a successful append: normalizes the chain in the background and returns at once.
 * A failure is recorded on the cursor (error name and code only) with a backoff; the sweep
 * retries when it expires. The `running` flag covers this process; the cursor lock
 * (`SKIP LOCKED`) keeps more than one process safe, and an append that finds the lock held by
 * another process is picked up by the next sweep.
 */
export function requestNormalize(chain: LedgerContext): void {
  schedule(chain).catch(() => {});
}

/**
 * Normalizes the chains whose ledger head is ahead of their cursor and whose backoff is over,
 * and the idle ones whose adapter versions are not the running code's (`ctxflow_stale_chains`).
 * The list comes from `ctxflow_pending_chains` (migration 0010): chain keys only, across
 * tenants, least recently served first, from a function owned by a BYPASSRLS role; the normalizing itself runs under
 * `withTenant` as usual. A failing chain does not stop the others.
 */
export async function sweepPending(): Promise<{
  chains: number;
  failed: number;
}> {
  type Row = {
    tenant_id: string;
    project_id: string;
    environment_id: string;
  };
  const db = useDb();
  const pending = await db.execute<Row>(
    sql`select * from ctxflow_pending_chains(${SWEEP_LIMIT})`,
  );
  // Idle chains written by other adapter versions: the runner resets and replays them.
  const stale = await db.execute<Row>(
    sql`select * from ctxflow_stale_chains(${defaultRegistry.versionTag()}, ${SWEEP_LIMIT})`,
  );
  const rows = new Map<string, Row>(
    [...pending, ...stale].map((r) => [
      `${r.tenant_id}/${r.project_id}/${r.environment_id}`,
      r,
    ]),
  );
  let chains = 0;
  let failed = 0;
  for (const row of rows.values()) {
    if (deadlineReached()) break;
    const chain: LedgerContext = {
      tenantId: row.tenant_id,
      projectId: row.project_id,
      environmentId: row.environment_id,
    };
    try {
      // Same path as the hook: a backlog left at the batch cap goes on in the background, and a
      // hook that arrives while this runs marks it for a rerun.
      await schedule(chain);
      chains += 1;
    } catch (error) {
      failed += 1;
      count("sweep_failures");
      logEvent(
        "error",
        "normalize.sweep_chain_failed",
        {
          tenantId: chain.tenantId,
          projectId: chain.projectId,
          environmentId: chain.environmentId,
          error: describeError(error),
        },
        error,
      );
    }
  }
  return { chains, failed };
}
