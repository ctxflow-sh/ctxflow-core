import { and, asc, eq } from "drizzle-orm";
import { environment, project } from "../../../../db/schema";

/** Environments of a project of the active organization. */
export default defineEventHandler(async (event) => {
  const { tenantId } = await requirePermission(event, {
    environment: ["read"],
  });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const db = useDb();
  const [parent] = await db
    .select({ id: project.id })
    .from(project)
    .where(and(eq(project.tenantId, tenantId), eq(project.id, projectId)));
  if (!parent) {
    throw createError({ statusCode: 404, statusMessage: "Project not found" });
  }
  return db
    .select()
    .from(environment)
    .where(
      and(
        eq(environment.tenantId, tenantId),
        eq(environment.projectId, projectId),
      ),
    )
    .orderBy(asc(environment.createdAt));
});
