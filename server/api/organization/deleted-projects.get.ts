import type { PendingDeletion } from "#shared/purge";
import { listPendingDeletions } from "../../purge";

/** The projects of the active organization that are deleted and can still be restored (owner, admin). */
export default defineEventHandler(async (event): Promise<PendingDeletion[]> => {
  const ctx = await requirePermission(event, { project: ["delete"] });
  return listPendingDeletions("project", ctx.tenantId, null);
});
