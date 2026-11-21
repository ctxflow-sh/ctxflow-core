import { and, eq } from "drizzle-orm";
import { project } from "../../../db/schema";

/** One project of the active organization. */
export default defineEventHandler(async (event) => {
  const ctx = await requirePermission(event, { project: ["read"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const [found] = await withTenant(
    ctx,
    (tx) =>
      tx
        .select()
        .from(project)
        .where(
          and(eq(project.tenantId, ctx.tenantId), eq(project.id, projectId)),
        ),
    { projectId },
  );
  if (!found) {
    throw createError({ statusCode: 404, statusMessage: "Project not found" });
  }
  return found;
});
