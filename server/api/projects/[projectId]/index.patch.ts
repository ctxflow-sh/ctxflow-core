import { and, eq } from "drizzle-orm";
import { createProjectSchema } from "#shared/tenancy";
import { project } from "../../../db/schema";

/** Renames a project. The slug is its stable identifier and does not change. */
export default defineEventHandler(async (event) => {
  const ctx = await requirePermission(event, { project: ["update"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const { name } = await readValidatedBody(event, createProjectSchema.parse);
  const [updated] = await withTenant(
    ctx,
    (tx) =>
      tx
        .update(project)
        .set({ name })
        .where(
          and(eq(project.tenantId, ctx.tenantId), eq(project.id, projectId)),
        )
        .returning(),
    { projectId },
  );
  if (!updated) {
    throw createError({ statusCode: 404, statusMessage: "Project not found" });
  }
  return updated;
});
