import { and, eq } from "drizzle-orm";
import {
  environmentStatusParamsSchema,
  type EnvironmentStatus,
} from "#shared/environment-status";
import { environment } from "../../../db/schema";

/**
 * Ingest status of an environment: receiving, silent, rejected, waiting or no key, from its keys
 * and the last event of its signals. Another tenant's environment is a 404.
 */
export default defineEventHandler(async (event): Promise<EnvironmentStatus> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId } = await getValidatedRouterParams(
    event,
    environmentStatusParamsSchema.parse,
  );
  const projectId = await requireEnvironmentProject(ctx, environmentId);
  return withTenant(
    ctx,
    async (tx) => {
      const [env] = await tx
        .select({ slug: environment.slug })
        .from(environment)
        .where(
          and(
            eq(environment.tenantId, ctx.tenantId),
            eq(environment.id, environmentId),
          ),
        );
      if (!env) {
        throw createError({
          statusCode: 404,
          statusMessage: "Environment not found",
        });
      }
      return readEnvironmentStatus(
        tx,
        { tenantId: ctx.tenantId, projectId, environmentId },
        env.slug,
        Date.now(),
      );
    },
    { projectId, snapshot: true },
  );
});
