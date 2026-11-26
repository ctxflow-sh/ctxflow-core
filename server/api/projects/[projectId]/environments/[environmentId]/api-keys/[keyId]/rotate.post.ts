import { and, eq, isNull } from "drizzle-orm";
import { rotateApiKeySchema, type CreatedApiKey } from "#shared/tenancy";
import { apiKey } from "../../../../../../../db/schema";

/**
 * Rotates an API key: creates a new key in the same environment and links the old one to it
 * (`replacedById`). The old key is not revoked: it keeps working until the user revokes it, so the
 * collector can switch without losing data. The full secret of the new key is in this response
 * only. A revoked or already replaced key is a 409; a key of another environment is a 404.
 */
export default defineEventHandler(async (event): Promise<CreatedApiKey> => {
  const ctx = await requirePermission(event, { apiKey: ["create"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const environmentId = getRouterParam(event, "environmentId") ?? "";
  const keyId = getRouterParam(event, "keyId") ?? "";
  const { name } = await readValidatedBody(event, rotateApiKeySchema.parse);
  const { secret, prefix, hash } = generateApiKey();
  return withTenant(
    ctx,
    async (tx) => {
      const ofKey = and(
        eq(apiKey.tenantId, ctx.tenantId),
        eq(apiKey.projectId, projectId),
        eq(apiKey.environmentId, environmentId),
        eq(apiKey.id, keyId),
      );
      // Locks the old key: two rotations at once cannot both link it.
      const [old] = await tx
        .select({
          revokedAt: apiKey.revokedAt,
          replacedById: apiKey.replacedById,
        })
        .from(apiKey)
        .where(ofKey)
        .for("update");
      if (!old) {
        throw createError({
          statusCode: 404,
          statusMessage: "API key not found",
        });
      }
      if (old.revokedAt !== null || old.replacedById !== null) {
        throw createError({
          statusCode: 409,
          statusMessage: "API key already revoked or replaced",
        });
      }
      const [created] = await tx
        .insert(apiKey)
        .values({
          id: crypto.randomUUID(),
          tenantId: ctx.tenantId,
          projectId,
          environmentId,
          name,
          prefix,
          hash,
          createdBy: ctx.userId,
        })
        .returning(apiKeySummaryColumns);
      if (!created) throw new Error("api_key insert returned no row");
      await tx
        .update(apiKey)
        .set({ replacedById: created.id })
        .where(and(ofKey, isNull(apiKey.replacedById)));
      return { ...toApiKeySummary(created), secret };
    },
    { projectId },
  );
});
