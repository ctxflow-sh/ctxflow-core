import {
  neighboursQuerySchema,
  turnParamsSchema,
  type TurnSummary,
} from "#shared/agent-read";
import {
  findOpenTurn,
  turnNeighbours,
} from "../../../../../analytics/turn-context";

/** The turns around one turn of its conversation (up to `radius` each side), for the turn tabs. */
export default defineEventHandler(async (event): Promise<TurnSummary[]> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId, turnId } = await getValidatedRouterParams(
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
      const open = await findOpenTurn(tx, chain, turnId);
      if (!open) return null;
      if (open.conversationId === null) return [];
      return turnNeighbours(
        tx,
        chain,
        { ...open, conversationId: open.conversationId },
        radius,
      );
    },
    { snapshot: true },
  );
  if (found === null) {
    throw createError({ statusCode: 404, statusMessage: "Turn not found" });
  }
  return found;
});
