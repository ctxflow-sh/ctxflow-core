import type { DeleteImpact } from "#shared/purge";
import { pendingImpactIn } from "../../../../../purge/impact";

/** What "Delete now" removes for an environment that is pending deletion (owner, admin): counts only. */
export default defineEventHandler(async (event): Promise<DeleteImpact> => {
  const { tenantId } = await requirePermission(event, {
    environment: ["delete"],
  });
  return pendingImpactIn("environment", {
    tenantId,
    projectId: getRouterParam(event, "projectId") ?? "",
    environmentId: getRouterParam(event, "environmentId") ?? "",
  });
});
