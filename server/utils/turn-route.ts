import { turnParamsSchema } from "#shared/agent-read";
import { loadTurn, type TurnView } from "../analytics/turns";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "./tenant";

type Event = Parameters<typeof requirePermission>[0];

/**
 * Runs a read of the turn a route names (`environmentId`, `turnRef`) as the caller:
 * `environment:read`, one read-only snapshot, and a 404 when the environment has no such turn or `read` returns null.
 */
export async function readTurn<T>(
  event: Event,
  read: (
    tx: TenantTx,
    chain: LedgerContext,
    view: TurnView,
  ) => Promise<T | null>,
): Promise<T> {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId, turnRef } = await getValidatedRouterParams(
    event,
    turnParamsSchema.parse,
  );
  const found = await withEnvironment(
    ctx,
    environmentId,
    async (tx, chain) => {
      const view = await loadTurn(tx, chain, turnRef);
      return view === null ? null : read(tx, chain, view);
    },
    { snapshot: true },
  );
  if (found === null) {
    throw createError({ statusCode: 404, statusMessage: "Turn not found" });
  }
  return found;
}
