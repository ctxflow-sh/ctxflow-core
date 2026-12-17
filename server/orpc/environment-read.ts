import type { Permissions } from "#shared/access";
import type { MetricsQuery } from "#shared/metrics";
import { requireAgent } from "../analytics/slice.repo";
import { raisedToFloor } from "../db/ledger-floor";
import type { LedgerContext } from "../ledger";
import type { TenantContext } from "../utils/tenant-context";
import { withEnvironment } from "../utils/tenant";
import type { Tx } from "../utils/tenant";

/** The permission of every read of an environment. */
export const readEnvironment: Permissions = { environment: ["read"] };

/** A read of an environment slice: the transaction, the chain, the validated query and the caller. */
export type SliceRead<Q extends MetricsQuery, T> = (
  tx: Tx,
  chain: LedgerContext,
  query: Q,
  ctx: TenantContext,
) => Promise<T>;

/** Runs `read` over the environment as the caller, in one read-only snapshot (NOT_FOUND for an unknown one). */
export function inEnvironment<T>(
  tenant: TenantContext,
  environmentId: string,
  read: (tx: Tx, chain: LedgerContext) => Promise<T>,
): Promise<T> {
  return withEnvironment(tenant, environmentId, read, { snapshot: true });
}

/**
 * Runs a read of an environment slice (`from`, `to`, `agent` and the rest of `query`) as the
 * caller: one read-only snapshot, and a NOT_FOUND for an agent with no turn span in the window.
 * `read` also gets the caller's context (role). Another tenant's environment is a NOT_FOUND as well.
 */
export function inSlice<Q extends MetricsQuery, T>(
  tenant: TenantContext,
  environmentId: string,
  query: Q,
  read: SliceRead<Q, T>,
): Promise<T> {
  return withEnvironment(
    tenant,
    environmentId,
    async (tx, chain) => {
      // The window starts no earlier than the ledger retention floor of the environment.
      const windowed = raisedToFloor(query, chain);
      // Both are queued on the transaction's connection together: one round trip, not two.
      const [, result] = await Promise.all([
        windowed.agent === undefined
          ? undefined
          : requireAgent(tx, chain, windowed.agent, windowed),
        read(tx, chain, windowed, tenant),
      ]);
      return result;
    },
    { snapshot: true },
  );
}
