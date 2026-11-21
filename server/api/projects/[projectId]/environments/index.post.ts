import { and, eq } from "drizzle-orm";
import { createEnvironmentSchema } from "../../../../../shared/tenancy";
import { slugify } from "../../../../../shared/slug";
import { environment, project } from "../../../../db/schema";

/** Creates an environment in a project of the active organization. */
export default defineEventHandler(async (event) => {
  const ctx = await requirePermission(event, {
    environment: ["create"],
  });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const { name } = await readValidatedBody(
    event,
    createEnvironmentSchema.parse,
  );
  const slug = slugify(name);
  if (slug === "") {
    throw createError({ statusCode: 400, statusMessage: "Invalid name" });
  }
  try {
    return await withTenant(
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
        const [created] = await tx
          .insert(environment)
          .values({
            id: crypto.randomUUID(),
            tenantId: ctx.tenantId,
            projectId,
            name,
            slug,
          })
          .returning();
        if (!created) throw new Error("environment insert returned no row");
        return created;
      },
      { projectId },
    );
  } catch (error) {
    if (isUniqueViolation(error)) {
      throw createError({
        statusCode: 409,
        statusMessage: "An environment with this name already exists",
      });
    }
    throw error;
  }
});
