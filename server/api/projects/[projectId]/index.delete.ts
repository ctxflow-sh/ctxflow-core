import { PURGE_GRACE_DAYS, type DeleteResult } from "#shared/purge";
import { markDeleted } from "../../../purge";

/**
 * Deletes a project with its environments: it disappears at once and its API keys stop working
 * (401); its data is purged after the grace period (ADR-021). 404 for a missing or deleted project.
 */
export default defineEventHandler(async (event): Promise<DeleteResult> => {
  const ctx = await requirePermission(event, { project: ["delete"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const { purgeAfter } = await markDeleted(
    "project",
    { tenantId: ctx.tenantId, projectId },
    ctx.userId,
  );
  return { purgeAfter: purgeAfter.toISOString(), graceDays: PURGE_GRACE_DAYS };
});
