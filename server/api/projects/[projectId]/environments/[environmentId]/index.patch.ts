import { and, eq } from "drizzle-orm";
import { createEnvironmentSchema } from "#shared/tenancy";
import { environment } from "../../../../../db/schema";

/** Renames an environment. The slug is its stable identifier and does not change. */
export default defineEventHandler(async (event) => {
  const ctx = await requirePermission(event, { environment: ["update"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const environmentId = getRouterParam(event, "environmentId") ?? "";
  const { name } = await readValidatedBody(
    event,
    createEnvironmentSchema.parse,
  );
  const [updated] = await withTenant(
    ctx,
    (tx) =>
      tx
        .update(environment)
        .set({ name })
        .where(
          and(
            eq(environment.tenantId, ctx.tenantId),
            eq(environment.projectId, projectId),
            eq(environment.id, environmentId),
          ),
        )
        .returning(),
    { projectId },
  );
  if (!updated) {
    throw createError({
      statusCode: 404,
      statusMessage: "Environment not found",
    });
  }
  return updated;
});
