import type { PurgeNowResult } from "#shared/purge";
import { purgeNow } from "../../../../../purge";

/**
 * "Delete now" for an environment that is pending deletion (owner, admin): marks it to be purged
 * without waiting for the grace period and starts the purge. It cannot be undone. 404 when it is
 * not marked deleted; 409 when its project is deleted too.
 */
export default defineEventHandler(async (event): Promise<PurgeNowResult> => {
  const ctx = await requirePermission(event, { environment: ["delete"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const environmentId = getRouterParam(event, "environmentId") ?? "";
  await purgeNow(
    "environment",
    { tenantId: ctx.tenantId, projectId, environmentId },
    ctx.userId,
  );
  return { purging: true };
});
