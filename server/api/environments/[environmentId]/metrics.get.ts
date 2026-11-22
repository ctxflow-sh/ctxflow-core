import { environmentParamsSchema } from "#shared/agent-read";
import { metricsQuerySchema, type EnvironmentMetrics } from "#shared/metrics";
import { environmentMetrics } from "../../../analytics/metrics";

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
    return withTenant(
      ctx,
      (tx) =>
        environmentMetrics(
          tx,
          { tenantId: ctx.tenantId, projectId, environmentId },
          query,
        ),
      { projectId, snapshot: true },
    );
  },
);
