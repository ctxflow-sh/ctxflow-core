import { and, eq, isNull, sql } from "drizzle-orm";
import type { ApiKeySummary } from "#shared/tenancy";
import { apiKey } from "../../../../../../../db/schema";

/**
 * Revokes one API key of an environment. Revoked keys stop resolving at once. When the key was the
 * replacement of a rotation, the old key (still active) is unlinked: it is a plain active key again
 * and can be rotated once more.
 */
export default defineEventHandler(async (event): Promise<ApiKeySummary> => {
  const ctx = await requirePermission(event, { apiKey: ["revoke"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const environmentId = getRouterParam(event, "environmentId") ?? "";
  const keyId = getRouterParam(event, "keyId") ?? "";
  const inEnvironment = and(
    eq(apiKey.tenantId, ctx.tenantId),
    eq(apiKey.projectId, projectId),
    eq(apiKey.environmentId, environmentId),
  );
  const [revoked] = await withTenant(
    ctx,
    async (tx) => {
      const rows = await tx
        .update(apiKey)
        .set({ revokedAt: sql`now()` })
        .where(
          and(inEnvironment, eq(apiKey.id, keyId), isNull(apiKey.revokedAt)),
        )
        .returning(apiKeySummaryColumns);
      if (rows.length > 0)
        await tx
          .update(apiKey)
          .set({ replacedById: null })
          .where(
            and(
              inEnvironment,
              eq(apiKey.replacedById, keyId),
              isNull(apiKey.revokedAt),
            ),
          );
      return rows;
    },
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
