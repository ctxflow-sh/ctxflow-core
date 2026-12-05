import type { DeleteImpact } from "#shared/purge";
import { deleteImpact } from "../../../../../purge/impact";

/** What deleting the environment removes (R4): spans (approximate), active keys, last ingest. */
export default defineEventHandler(async (event): Promise<DeleteImpact> => {
  const ctx = await requirePermission(event, { environment: ["delete"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const environmentId = getRouterParam(event, "environmentId") ?? "";
  return withTenant(
    ctx,
    (tx) =>
      deleteImpact(tx, "environment", {
        tenantId: ctx.tenantId,
        projectId,
        environmentId,
      }),
    { projectId, snapshot: true },
  );
});
