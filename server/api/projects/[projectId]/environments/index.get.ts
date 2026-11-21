import { and, asc, eq } from "drizzle-orm";
import { environment } from "../../../../db/schema";

/** Environments of a project of the active organization. */
export default defineEventHandler(async (event) => {
  const { tenantId } = await requirePermission(event, {
    environment: ["read"],
  });
  const projectId = getRouterParam(event, "projectId") ?? "";
  return useDb()
    .select()
    .from(environment)
    .where(
      and(
        eq(environment.tenantId, tenantId),
        eq(environment.projectId, projectId),
      ),
    )
    .orderBy(asc(environment.createdAt));
});
