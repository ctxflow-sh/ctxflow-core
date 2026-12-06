import { and, eq } from "drizzle-orm";
import {
  environmentSettingsPatchSchema,
  type EnvironmentSettings,
} from "#shared/tenancy";
import { environment } from "../../../../../db/schema";

/**
 * Changes the settings of an environment (ADR-021): the days its ledger is kept, or null to keep
 * it forever. The scheduled task `ledger:sweep` deletes what is older.
 */
export default defineEventHandler(
  async (event): Promise<EnvironmentSettings> => {
    const ctx = await requirePermission(event, { environment: ["update"] });
    const projectId = getRouterParam(event, "projectId") ?? "";
    const environmentId = getRouterParam(event, "environmentId") ?? "";
    const patch = await readValidatedBody(
      event,
      environmentSettingsPatchSchema.parse,
    );
    const [updated] = await withTenant(
      ctx,
      (tx) =>
        tx
          .update(environment)
          .set(patch)
          .where(
            and(
              eq(environment.tenantId, ctx.tenantId),
              eq(environment.projectId, projectId),
              eq(environment.id, environmentId),
            ),
          )
          .returning({ ledgerRetentionDays: environment.ledgerRetentionDays }),
      { projectId },
    );
    if (!updated) {
      throw createError({
        statusCode: 404,
        statusMessage: "Environment not found",
      });
    }
    return updated;
  },
);
