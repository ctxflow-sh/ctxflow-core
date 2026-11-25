import {
  environmentStatusParamsSchema,
  type EnvironmentStatus,
} from "#shared/environment-status";

/**
 * Ingest status of an environment: the agent and the observers apart, or rejected / no key from the
 * keys. Another tenant's environment is a 404. One transaction reads the environment, its signals
 * and its keys.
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
      const [row] = await readEnvironmentStatuses(
        tx,
        ctx,
        projectId,
        environmentId,
      );
      if (!row) {
        throw createError({
          statusCode: 404,
          statusMessage: "Environment not found",
        });
      }
      return row.status;
    },
    { projectId, snapshot: true },
  );
});
