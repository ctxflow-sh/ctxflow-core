import { and, eq } from "drizzle-orm";
import {
  createApiKeySchema,
  type CreatedApiKey,
} from "../../../../../../../shared/tenancy";
import { apiKey, environment } from "../../../../../../db/schema";

/** Creates an API key. The full secret is in this response only; just its hash is stored. */
export default defineEventHandler(async (event): Promise<CreatedApiKey> => {
  const ctx = await requirePermission(event, { apiKey: ["create"] });
  const projectId = getRouterParam(event, "projectId") ?? "";
  const environmentId = getRouterParam(event, "environmentId") ?? "";
  const { name } = await readValidatedBody(event, createApiKeySchema.parse);
  const { secret, prefix, hash } = generateApiKey();
  return withTenant(
    ctx,
    async (tx) => {
      const [env] = await tx
        .select({ id: environment.id })
        .from(environment)
        .where(
          and(
            eq(environment.tenantId, ctx.tenantId),
            eq(environment.projectId, projectId),
            eq(environment.id, environmentId),
          ),
        );
      if (!env) {
        throw createError({
          statusCode: 404,
          statusMessage: "Environment not found",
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
        .returning({
          id: apiKey.id,
          name: apiKey.name,
          prefix: apiKey.prefix,
          createdAt: apiKey.createdAt,
          lastUsedAt: apiKey.lastUsedAt,
          revokedAt: apiKey.revokedAt,
        });
      if (!created) throw new Error("api_key insert returned no row");
      return { ...toApiKeySummary(created), secret };
    },
    { projectId },
  );
});
