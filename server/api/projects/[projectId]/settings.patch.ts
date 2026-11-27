import { and, eq } from "drizzle-orm";
import {
  projectSettingsPatchSchema,
  type ProjectSettings,
} from "#shared/tenancy";
import { project } from "../../../db/schema";

/** Changes the text settings of a project (ADR-014): «Store text» and the retention in days. */
export default defineEventHandler(async (event): Promise<ProjectSettings> => {
  const ctx = await requirePermission(event, { project: ["update"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const patch = await readValidatedBody(
    event,
    projectSettingsPatchSchema.parse,
  );
  const [updated] = await withTenant(
    ctx,
    (tx) =>
      tx
        .update(project)
        .set(patch)
        .where(
          and(eq(project.tenantId, ctx.tenantId), eq(project.id, projectId)),
        )
        .returning({
          storeText: project.storeText,
          textRetentionDays: project.textRetentionDays,
        }),
    { projectId },
  );
  if (!updated) {
    throw createError({ statusCode: 404, statusMessage: "Project not found" });
  }
  return updated;
});
