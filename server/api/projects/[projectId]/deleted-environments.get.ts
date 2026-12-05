import type { PendingDeletion } from "#shared/purge";
import { listPendingDeletions } from "../../../purge";

/** The environments of a project that are deleted and can still be restored (owner, admin). */
export default defineEventHandler(async (event): Promise<PendingDeletion[]> => {
  const ctx = await requirePermission(event, { environment: ["delete"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  return listPendingDeletions("environment", ctx.tenantId, projectId);
});
