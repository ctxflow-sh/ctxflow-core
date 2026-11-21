import { and, eq } from "drizzle-orm";
import { project } from "../../../db/schema";

/** One project of the active organization. */
export default defineEventHandler(async (event) => {
  const { tenantId } = await requirePermission(event, { project: ["read"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const [found] = await useDb()
    .select()
    .from(project)
    .where(and(eq(project.tenantId, tenantId), eq(project.id, projectId)));
  if (!found) {
    throw createError({ statusCode: 404, statusMessage: "Project not found" });
  }
  return found;
});
