import { and, eq } from "drizzle-orm";
import { environmentParamsSchema } from "#shared/agent-read";
import { metricsQuerySchema, type EnvironmentMetrics } from "#shared/metrics";
import { environmentMetrics } from "../../../analytics/metrics";
import { agent } from "../../../db/schema";

/**
 * M3, M4, M5 and M8 of an environment as numerator and denominator, filtered by `from` (inclusive),
 * `to` (exclusive) and `agent`. A metric whose signals are missing is `unavailable` with the reason.
 */
export default defineEventHandler(
  async (event): Promise<EnvironmentMetrics> => {
    const ctx = await requirePermission(event, { environment: ["read"] });
    const { environmentId } = await getValidatedRouterParams(
      event,
      environmentParamsSchema.parse,
    );
    const query = await getValidatedQuery(event, metricsQuerySchema.parse);
    const projectId = await requireEnvironmentProject(ctx, environmentId);
    const chain = { tenantId: ctx.tenantId, projectId, environmentId };
    return withTenant(
      ctx,
      async (tx) => {
        if (query.agent !== undefined) {
          const [found] = await tx
            .select({ id: agent.id })
            .from(agent)
            .where(
              and(
                eq(agent.tenantId, chain.tenantId),
                eq(agent.projectId, chain.projectId),
                eq(agent.environmentId, chain.environmentId),
                eq(agent.id, query.agent),
              ),
            );
          if (found === undefined) {
            throw createError({
              statusCode: 404,
              statusMessage: "Agent not found",
            });
          }
        }
        return environmentMetrics(tx, chain, query);
      },
      { projectId, snapshot: true },
    );
  },
);
