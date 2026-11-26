import {
  environmentStatusParamsSchema,
  type EnvironmentStatus,
} from "#shared/environment-status";

/**
 * Ingest status of an environment: the agent and the ingestion apart, or rejected / no key from the
 * keys. Another tenant's environment is a 404. One transaction reads the environment, its signals
 * and its keys.
 */
export default defineEventHandler(async (event): Promise<EnvironmentStatus> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId } = await getValidatedRouterParams(
    event,
    environmentStatusParamsSchema.parse,
  );
  return withEnvironment(
    ctx,
    environmentId,
    async (tx, chain) => {
      const [row] = await readEnvironmentStatuses(
        tx,
        ctx,
        chain.projectId,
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
    { snapshot: true },
  );
});
