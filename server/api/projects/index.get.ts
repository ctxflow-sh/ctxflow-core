import { desc, eq } from "drizzle-orm";
import { project } from "../../db/schema";

/** Projects of the active organization. */
export default defineEventHandler(async (event) => {
  const { tenantId } = await requirePermission(event, { project: ["read"] });
  return useDb()
    .select()
    .from(project)
    .where(eq(project.tenantId, tenantId))
    .orderBy(desc(project.createdAt));
});
