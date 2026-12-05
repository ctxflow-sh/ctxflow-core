import { PURGE_GRACE_DAYS } from "#shared/purge";
import { markDeleted } from "../../../../../purge";

/**
 * Deletes an environment: it disappears at once and its API keys stop working (401); its data is
 * purged after the grace period (ADR-021). 404 for an environment that is missing or deleted.
 */
export default defineEventHandler(async (event) => {
  const ctx = await requirePermission(event, { environment: ["delete"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const environmentId = getRouterParam(event, "environmentId") ?? "";
  const { purgeAfter } = await markDeleted(
    "environment",
    { tenantId: ctx.tenantId, projectId, environmentId },
    ctx.userId,
  );
  return { purgeAfter: purgeAfter.toISOString(), graceDays: PURGE_GRACE_DAYS };
});
