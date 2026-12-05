import { and, eq } from "drizzle-orm";
import type { EnvironmentSettings } from "#shared/tenancy";
import { environment } from "../../../../../db/schema";

/** Settings of an environment (ADR-021): the days its ledger is kept, or null for forever. */
export default defineEventHandler(
  async (event): Promise<EnvironmentSettings> => {
    const ctx = await requirePermission(event, { environment: ["read"] });
    const projectId = getRouterParam(event, "projectId") ?? "";
    const environmentId = getRouterParam(event, "environmentId") ?? "";
    const [found] = await withTenant(
      ctx,
      (tx) =>
        tx
          .select({ ledgerRetentionDays: environment.ledgerRetentionDays })
          .from(environment)
          .where(
            and(
              eq(environment.tenantId, ctx.tenantId),
              eq(environment.projectId, projectId),
              eq(environment.id, environmentId),
            ),
          ),
      { projectId },
    );
    if (!found) {
      throw createError({
        statusCode: 404,
        statusMessage: "Environment not found",
      });
    }
    return found;
  },
);
