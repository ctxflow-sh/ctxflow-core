import { and, asc, eq } from "drizzle-orm";
import { environment, project } from "../../../../db/schema";

/** Environments of a project of the active organization. */
export default defineEventHandler(async (event) => {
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
      return tx
        .select()
        .from(environment)
        .where(
          and(
            eq(environment.tenantId, ctx.tenantId),
            eq(environment.projectId, projectId),
          ),
        )
        .orderBy(asc(environment.createdAt));
    },
    { projectId },
  );
});
