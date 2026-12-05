import { createProjectSchema, DEFAULT_ENVIRONMENTS } from "#shared/tenancy";
import { slugify } from "#shared/slug";
import { environment, project } from "../../db/schema";

/** Creates a project with the default environments in the active organization. */
export default defineEventHandler(async (event) => {
  const ctx = await requirePermission(event, {
    project: ["create"],
  });
  const { name } = await readValidatedBody(event, createProjectSchema.parse);
  const slug = slugify(name);
  if (slug === "") {
    throw createError({ statusCode: 400, statusMessage: "Invalid name" });
  }
  try {
    return await withTenant(ctx, async (tx) => {
      const [created] = await tx
        .insert(project)
        .values({ id: crypto.randomUUID(), tenantId: ctx.tenantId, name, slug })
        .returning();
      if (!created) throw new Error("project insert returned no row");
      // One statement gives every row the same `now()`: a distinct creation time per environment
      // keeps the listing (ordered by creation) in the order of `DEFAULT_ENVIRONMENTS`.
      const base = Date.now();
      const ledgerRetentionDays = defaultLedgerRetentionDays();
      await tx.insert(environment).values(
        DEFAULT_ENVIRONMENTS.map((env, index) => ({
          id: crypto.randomUUID(),
          tenantId: ctx.tenantId,
          projectId: created.id,
          createdAt: new Date(base + index),
          ledgerRetentionDays,
          ...env,
        })),
      );
      return created;
    });
  } catch (error) {
    if (isUniqueViolation(error)) {
      throw createError({
        statusCode: 409,
        statusMessage: "A project with this name already exists",
      });
    }
    throw error;
  }
});
