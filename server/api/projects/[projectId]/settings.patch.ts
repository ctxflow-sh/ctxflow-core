import { and, eq } from "drizzle-orm";
import {
  projectSettingsPatchSchema,
  type ProjectSettings,
} from "#shared/tenancy";
import { project } from "../../../db/schema";
import { checkCeiling, getEntitlements } from "../../../entitlements/resolve";

/** Changes the text settings of a project: «Store text» and the retention in days. A retention above `retention.max_days` is refused with 409 `limit_reached`. */
export default defineEventHandler(async (event): Promise<ProjectSettings> => {
  const ctx = await requirePermission(event, { project: ["update"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const patch = await readValidatedBody(
    event,
    projectSettingsPatchSchema.parse,
  );
  const entitlements = await getEntitlements(event);
  const scope = and(
    eq(project.tenantId, ctx.tenantId),
    eq(project.id, projectId),
  );
  return withTenant(
    ctx,
    async (tx) => {
      // 404 for a missing project comes before the limit check.
      const [found] = await tx
        .select({ id: project.id })
        .from(project)
        .where(scope);
      if (!found) {
        throw createError({
          statusCode: 404,
          statusMessage: "Project not found",
        });
      }
      if (patch.textRetentionDays !== undefined) {
        checkCeiling(
          entitlements,
          "retention.max_days",
          patch.textRetentionDays,
        );
      }
      const [updated] = await tx
        .update(project)
        .set(patch)
        .where(scope)
        .returning({
          storeText: project.storeText,
          textRetentionDays: project.textRetentionDays,
        });
      if (!updated) {
        throw createError({
          statusCode: 404,
          statusMessage: "Project not found",
        });
      }
      return updated;
    },
    { projectId },
  );
});
