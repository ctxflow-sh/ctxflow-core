import type { EnvironmentRow } from "#shared/environment-status";

/** Environments of a project of the active organization, each with its ingest status. */
export default defineEventHandler(async (event): Promise<EnvironmentRow[]> => {
  const ctx = await requirePermission(event, {
    environment: ["read"],
  });
  const projectId = getRouterParam(event, "projectId") ?? "";
  return withTenant(
    ctx,
    async (tx) => {
      await assertProjectInTenant(tx, ctx.tenantId, projectId);
      const rows = await readEnvironmentStatuses(tx, ctx, projectId);
      return rows.map((row) => ({
        ...row,
        createdAt: row.createdAt.toISOString(),
      }));
    },
    { projectId, snapshot: true },
  );
});
