import type { RestoreResult } from "#shared/purge";
import { restoreDeleted } from "../../../purge";

/**
 * Undoes the delete of a project inside its grace period (owner, admin): the project, the
 * environments deleted with it and the API keys that the delete revoked come back. 404 when it is
 * not marked deleted; 409 once its purge has started.
 */
export default defineEventHandler(async (event): Promise<RestoreResult> => {
  const ctx = await requirePermission(event, { project: ["delete"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  await restoreDeleted(
    "project",
    { tenantId: ctx.tenantId, projectId },
    ctx.userId,
  );
  return { restored: true };
});
