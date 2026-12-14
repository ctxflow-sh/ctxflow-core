import { withEnvironment, dbOf } from "./tenant";
import type { MetricsQuery } from "#shared/metrics";
import { requireAgent } from "../analytics/slice.repo";
import type { LedgerContext } from "../ledger";
import type { TenantContext } from "./tenant-context";
import type { TenantTx } from "./tenant";

/** A read of an environment slice: the transaction, the chain, the validated query and the caller. */
export type SliceRead<Q extends MetricsQuery, T> = (
  tx: TenantTx,
  chain: LedgerContext,
  query: Q,
  ctx: TenantContext,
) => Promise<T>;

/**
 * Runs a read of an environment slice as `ctx`: the environment's project, one read-only
 * snapshot, and a 404 for an `agent` with no turn span in the window. `read` also gets the
 * caller's context (role). Another tenant's environment is a 404 as well.
 */
export async function readEnvironmentSliceOf<Q extends MetricsQuery, T>(
  ctx: TenantContext,
  environmentId: string,
  query: Q,
  read: SliceRead<Q, T>,
): Promise<T> {
  return withEnvironment(
    ctx,
    environmentId,
    async (uow, chain) => {
      const tx = dbOf(uow);
      // Both are queued on the transaction's connection together: one round trip, not two.
      const [, result] = await Promise.all([
        query.agent === undefined
          ? undefined
          : requireAgent(tx, chain, query.agent, query),
        read(tx, chain, query, ctx),
      ]);
      return result;
    },
    { snapshot: true },
  );
}
