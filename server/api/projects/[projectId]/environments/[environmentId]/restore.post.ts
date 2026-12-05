import type { RestoreResult } from "#shared/purge";
import { restoreDeleted } from "../../../../../purge";

/**
 * Undoes the delete of an environment inside its grace period (owner, admin): it and the API keys
 * that the delete revoked come back. 404 when it is not marked deleted; 409 when its project is
 * deleted or once its purge has started.
 */
export default defineEventHandler(async (event): Promise<RestoreResult> => {
  const ctx = await requirePermission(event, { environment: ["delete"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const environmentId = getRouterParam(event, "environmentId") ?? "";
  await restoreDeleted(
    "environment",
    { tenantId: ctx.tenantId, projectId, environmentId },
    ctx.userId,
  );
  return { restored: true };
});
