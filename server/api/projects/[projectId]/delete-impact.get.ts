import type { DeleteImpact } from "#shared/purge";
import { deleteImpact } from "../../../purge/impact";

/** What deleting the project removes (R4): environments, spans (approximate), active keys, last ingest. */
export default defineEventHandler(async (event): Promise<DeleteImpact> => {
  const ctx = await requirePermission(event, { project: ["delete"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  return withTenant(
    ctx,
    (tx) => deleteImpact(tx, "project", { tenantId: ctx.tenantId, projectId }),
    { projectId, snapshot: true },
  );
});
