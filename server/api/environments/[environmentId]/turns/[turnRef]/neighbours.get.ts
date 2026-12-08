import {
  neighboursQuerySchema,
  turnParamsSchema,
  type TurnSummary,
} from "#shared/agent-read";
import { turnNeighbours } from "../../../../../analytics/turn-context";
import { loadTurn } from "../../../../../analytics/turns";

/** The turns around one turn of its conversation (up to `radius` each side), for the turn tabs. */
export default defineEventHandler(async (event): Promise<TurnSummary[]> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId, turnRef } = await getValidatedRouterParams(
    event,
    turnParamsSchema.parse,
  );
  const { radius } = await getValidatedQuery(
    event,
    neighboursQuerySchema.parse,
  );
  const found = await withEnvironment(
    ctx,
    environmentId,
    async (tx, chain) => {
      const open = await loadTurn(tx, chain, turnRef);
      return open === null ? null : turnNeighbours(tx, chain, open, radius);
    },
    { snapshot: true },
  );
  if (found === null) {
    throw createError({ statusCode: 404, statusMessage: "Turn not found" });
  }
  return found;
});
