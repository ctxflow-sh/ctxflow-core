import { turnParamsSchema } from "#shared/agent-read";
import { turnLineageSchema, type TurnLineage } from "#shared/lineage";
import { turnLineage } from "../../../../../analytics/lineage";

/**
 * C4 validity and C6 source state of every context item of a turn at the time of its retrieval,
 * with the reason (M12). Read at request time from the lineage view: no cache. T5 folds this into
 * the turn detail (`ContextItemView.lineage`).
 */
export default defineEventHandler(async (event): Promise<TurnLineage> => {
  const params = await getValidatedRouterParams(event, turnParamsSchema.parse);
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId, turnId } = params;
  const projectId = await requireEnvironmentProject(ctx, environmentId);
  const chain = { tenantId: ctx.tenantId, projectId, environmentId };
  const found = await withTenant(ctx, (tx) => turnLineage(tx, chain, turnId), {
    projectId,
    snapshot: true,
  });
  if (found === null) {
    throw createError({ statusCode: 404, statusMessage: "Turn not found" });
  }
  // The response is the contract: a row the schema rejects is a server bug, not a client one.
  return turnLineageSchema.parse(found);
});
