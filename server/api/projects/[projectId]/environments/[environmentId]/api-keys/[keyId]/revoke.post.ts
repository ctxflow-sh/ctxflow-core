import { and, eq, isNull, sql } from "drizzle-orm";
import type { ApiKeySummary } from "../../../../../../../../shared/tenancy";
import { apiKey } from "../../../../../../../db/schema";

/** Revokes one API key of an environment. Revoked keys stop resolving at once. */
export default defineEventHandler(async (event): Promise<ApiKeySummary> => {
  const ctx = await requirePermission(event, { apiKey: ["revoke"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const environmentId = getRouterParam(event, "environmentId") ?? "";
  const keyId = getRouterParam(event, "keyId") ?? "";
  const [revoked] = await withTenant(
    ctx,
    (tx) =>
      tx
        .update(apiKey)
        .set({ revokedAt: sql`now()` })
        .where(
          and(
            eq(apiKey.tenantId, ctx.tenantId),
            eq(apiKey.projectId, projectId),
            eq(apiKey.environmentId, environmentId),
            eq(apiKey.id, keyId),
            isNull(apiKey.revokedAt),
          ),
        )
        .returning({
          id: apiKey.id,
          name: apiKey.name,
          prefix: apiKey.prefix,
          createdAt: apiKey.createdAt,
          lastUsedAt: apiKey.lastUsedAt,
          revokedAt: apiKey.revokedAt,
        }),
    { projectId },
  );
  if (!revoked) {
    throw createError({
      statusCode: 404,
      statusMessage: "Active API key not found",
    });
  }
  return toApiKeySummary(revoked);
});
