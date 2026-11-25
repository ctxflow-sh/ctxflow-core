import { and, eq } from "drizzle-orm";
import type { EnvironmentRow } from "#shared/environment-status";
import { project } from "../../../../db/schema";

/** Environments of a project of the active organization, each with its ingest status. */
export default defineEventHandler(async (event): Promise<EnvironmentRow[]> => {
  const ctx = await requirePermission(event, {
    environment: ["read"],
  });
  const projectId = getRouterParam(event, "projectId") ?? "";
  return withTenant(
    ctx,
    async (tx) => {
      const [parent] = await tx
        .select({ id: project.id })
        .from(project)
        .where(
          and(eq(project.tenantId, ctx.tenantId), eq(project.id, projectId)),
        );
      if (!parent) {
        throw createError({
          statusCode: 404,
          statusMessage: "Project not found",
        });
      }
      const rows = await readEnvironmentStatuses(tx, ctx, projectId);
      return rows.map((row) => ({
        ...row,
        createdAt: row.createdAt.toISOString(),
      }));
    },
    { projectId, snapshot: true },
  );
});
