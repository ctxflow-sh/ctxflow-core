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
import { Semaphore } from "./limit";
import { count, logEvent } from "./metrics";
import { normalizeChain } from "./runner";

export {
  defaultRegistry,
  normalizeChain,
  type NormalizeOptions,
  type NormalizeResult,
} from "./runner";
export { AdapterRegistry, detectDialects } from "./registry";
export { counterSnapshot } from "./metrics";
export { resetNormalization } from "./reset";
export { listBlockedChains, type BlockedChain } from "./blocked";
export type { Adapter, AdapterInput, Entities } from "./types";

/**
 * Background normalizations of this process that run at once (hook and sweep together): each
 * holds a pooled connection for its batch, and `/v1/traces` needs the rest of the pool.
 */
const BACKGROUND_CONCURRENCY = 2;
/** Chains the sweep takes per run. */
const SWEEP_LIMIT = 200;

const limit = new Semaphore(BACKGROUND_CONCURRENCY);

const chainId = (c: LedgerContext) =>
  `${c.tenantId}/${c.projectId}/${c.environmentId}`;

/** Chains being normalized by this process; `true` means an append arrived meanwhile. */
const running = new Map<string, boolean>();

/**
 * Hook after a successful append: normalizes the chain in the background and returns at once.
 * A failure is recorded on the cursor (error name and code only) with a backoff; the sweep
 * retries when it expires. The map only avoids piling up runs of one chain in this process; the
 * cursor lock (`SKIP LOCKED`) keeps more than one process safe.
 */
export function requestNormalize(chain: LedgerContext): void {
  const id = chainId(chain);
  if (running.has(id)) {
    running.set(id, true);
    return;
  }
  running.set(id, false);
  void (async () => {
    try {
      let more = false;
      do {
        running.set(id, false);
        // One slot per call (a capped number of batches): a chain with a long backlog queues
        // again behind the others instead of holding the slot.
        more = (await limit.run(() => normalizeChain(chain))).more;
      } while (more || running.get(id) === true);
    } catch {
      // Already logged and stored on the cursor by `normalizeChain`.
    } finally {
      running.delete(id);
    }
  })();
}

/**
 * Normalizes the chains whose ledger head is ahead of their cursor and whose backoff is over.
 * The list comes from `ctxflow_pending_chains` (migration 0010): chain keys only, across
 * tenants, least recently served first, from a function owned by a BYPASSRLS role; the normalizing itself runs under
 * `withTenant` as usual. A failing chain does not stop the others.
 */
export async function sweepPending(): Promise<{
  chains: number;
  failed: number;
}> {
  const pending = await useDb().execute<{
    tenant_id: string;
    project_id: string;
    environment_id: string;
  }>(sql`select * from ctxflow_pending_chains(${SWEEP_LIMIT})`);
  let chains = 0;
  let failed = 0;
  for (const row of pending) {
    const chain: LedgerContext = {
      tenantId: row.tenant_id,
      projectId: row.project_id,
      environmentId: row.environment_id,
    };
    try {
      const result = await limit.run(() => normalizeChain(chain));
      chains += 1;
      // Backlog left at the batch cap: continue in the background, behind the other chains.
      if (result.more) requestNormalize(chain);
    } catch (error) {
      failed += 1;
      count("sweep_failures");
      logEvent("normalize.sweep_chain_failed", {
        tenantId: chain.tenantId,
        projectId: chain.projectId,
        environmentId: chain.environmentId,
        error: describeError(error),
      });
    }
  }
  return { chains, failed };
}
