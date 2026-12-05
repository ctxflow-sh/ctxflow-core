import { and, desc, eq } from "drizzle-orm";
import type { ApiKeySummary } from "#shared/tenancy";
import { apiKey } from "../../../../../../db/schema";

/** API keys of an environment, newest first. Never includes the hash. */
export default defineEventHandler(async (event): Promise<ApiKeySummary[]> => {
  const ctx = await requirePermission(event, { apiKey: ["read"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const environmentId = getRouterParam(event, "environmentId") ?? "";
  const rows = await withEnvironment(ctx, environmentId, (tx, chain) => {
    // A live environment of another project is a 404 too.
    if (chain.projectId !== projectId) {
      throw createError({
        statusCode: 404,
        statusMessage: "Environment not found",
      });
    }
    return tx
      .select(apiKeySummaryColumns)
      .from(apiKey)
      .where(
        and(
          eq(apiKey.tenantId, ctx.tenantId),
          eq(apiKey.projectId, projectId),
          eq(apiKey.environmentId, environmentId),
        ),
      )
      .orderBy(desc(apiKey.createdAt));
  });
  return rows.map(toApiKeySummary);
});
