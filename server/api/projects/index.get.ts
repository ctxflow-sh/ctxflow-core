import { desc, eq } from "drizzle-orm";
import { project } from "../../db/schema";

/** Projects of the active organization. */
export default defineEventHandler(async (event) => {
  const ctx = await requirePermission(event, { project: ["read"] });
  return withTenant(ctx, (tx) =>
    tx
      .select()
      .from(project)
      .where(eq(project.tenantId, ctx.tenantId))
      .orderBy(desc(project.createdAt)),
  );
});
