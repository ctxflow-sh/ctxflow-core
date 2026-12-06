import type { DeleteImpact } from "#shared/purge";
import { pendingImpactIn } from "../../../purge/impact";

/** What "Delete now" removes for a project that is pending deletion (owner, admin): counts only. */
export default defineEventHandler(async (event): Promise<DeleteImpact> => {
  const { tenantId } = await requirePermission(event, { project: ["delete"] });
  return pendingImpactIn("project", {
    tenantId,
    projectId: getRouterParam(event, "projectId") ?? "",
  });
});
