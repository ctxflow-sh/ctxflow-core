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
      const now = Date.now();
      const rows: EnvironmentRow[] = [];
      for (const env of await readEnvironments(tx, ctx.tenantId, projectId)) {
        rows.push({
          id: env.id,
          projectId: env.projectId,
          name: env.name,
          slug: env.slug,
          createdAt: env.createdAt.toISOString(),
          status: await readEnvironmentStatus(
            tx,
            {
              tenantId: ctx.tenantId,
              projectId,
              environmentId: env.id,
            },
            env.slug,
            now,
          ),
        });
      }
      return rows;
    },
    { projectId, snapshot: true },
  );
});
