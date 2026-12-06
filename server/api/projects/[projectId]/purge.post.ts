import type { PurgeNowResult } from "#shared/purge";
import { purgeNow } from "../../../purge";

/**
 * "Delete now" for a project that is pending deletion (owner, admin): marks it, and the
 * environments deleted with it, to be purged without waiting for the grace period, and starts the
 * purge. It cannot be undone. 404 when it is not marked deleted; 409 when its organization is
 * deleted too.
 */
export default defineEventHandler(async (event): Promise<PurgeNowResult> => {
  const ctx = await requirePermission(event, { project: ["delete"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  await purgeNow("project", { tenantId: ctx.tenantId, projectId }, ctx.userId);
  return { purging: true };
});
