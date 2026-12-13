import type { z } from "zod";
import { environmentParamsSchema } from "#shared/agent-read";
import type { MetricsQuery } from "#shared/metrics";
import { requireAgent } from "../analytics/slice";
import type { LedgerContext } from "../ledger";
import type { TenantContext } from "./require-permission";
import type { TenantTx } from "./tenant";

type Event = Parameters<typeof requirePermission>[0];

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
    async (tx, chain) => {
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

/**
 * Runs a read of an environment slice (`from`, `to`, `agent` and the query of `schema`) as the
 * caller: `environment:read`, then `readEnvironmentSliceOf`.
 */
export async function readEnvironmentSlice<Q extends MetricsQuery, T>(
  event: Event,
  schema: z.ZodType<Q>,
  read: SliceRead<Q, T>,
): Promise<T> {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId } = await getValidatedRouterParams(
    event,
    environmentParamsSchema.parse,
  );
  const query = await getValidatedQuery(event, schema.parse);
  return readEnvironmentSliceOf(ctx, environmentId, query, read);
}
