import { createEnvironmentSchema } from "#shared/tenancy";
import { slugify } from "#shared/slug";
import { environment } from "../../../../db/schema";
import { capToLimit, getEntitlements } from "../../../../entitlements/resolve";

/** Creates an environment in a project of the active organization. */
export default defineEventHandler(async (event) => {
  const ctx = await requirePermission(event, {
    environment: ["create"],
  });
  const entitlements = await getEntitlements(event);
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
        await assertProjectInTenant(tx, ctx.tenantId, projectId, {
          lock: true,
        });
        const [created] = await tx
          .insert(environment)
          .values({
            id: crypto.randomUUID(),
            tenantId: ctx.tenantId,
            projectId,
            name,
            slug,
            ledgerRetentionDays: capToLimit(
              entitlements,
              "retention.max_days",
              defaultLedgerRetentionDays(),
            ),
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
