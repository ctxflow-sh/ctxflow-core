import { and, desc, eq } from "drizzle-orm";
import type { ApiKeySummary } from "../../../../../../../shared/tenancy";
import { apiKey } from "../../../../../../db/schema";

/** API keys of an environment, newest first. Never includes the hash. */
export default defineEventHandler(async (event): Promise<ApiKeySummary[]> => {
  const ctx = await requirePermission(event, { apiKey: ["read"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const environmentId = getRouterParam(event, "environmentId") ?? "";
  const rows = await withTenant(
    ctx,
    (tx) =>
      tx
        .select({
          id: apiKey.id,
          name: apiKey.name,
          prefix: apiKey.prefix,
          createdAt: apiKey.createdAt,
          lastUsedAt: apiKey.lastUsedAt,
          revokedAt: apiKey.revokedAt,
        })
        .from(apiKey)
        .where(
          and(
            eq(apiKey.tenantId, ctx.tenantId),
            eq(apiKey.projectId, projectId),
            eq(apiKey.environmentId, environmentId),
          ),
        )
        .orderBy(desc(apiKey.createdAt)),
    { projectId },
  );
  return rows.map(toApiKeySummary);
});
