import {
  assertProjectInTenant,
  withEnvironment,
  withTenant,
  dbOf,
} from "../../utils/tenant";
import { defaultLedgerRetentionDays } from "../../utils/ledger-retention";
import { isUniqueViolation } from "../../utils/db-errors";
import { and, desc, eq, isNull, sql } from "drizzle-orm";
import {
  endUserErasureResultSchema,
  endUserSearchResultSchema,
  pendingErasureListSchema,
} from "#shared/end-user-erasure";
import { slugOrThrow } from "../../utils/slug";
import { toDeleteResult } from "#shared/purge";
import { ignoredAttributesSchema } from "#shared/capabilities";
import { os } from "../base";
import { viaH3 } from "../h3-bridge";
import { permission } from "../middleware";
import { apiKey, environment } from "../../db/schema";
import { capToLimit, checkCeiling } from "../../entitlements/resolve";
import { getEntitlements } from "../../http/get-entitlements";
import {
  cancelErasure,
  listPendingErasures,
  requestErasure,
  searchEndUser,
} from "../../erasure";
import { markDeleted, purgeNow, restoreDeleted } from "../../purge";
import { deleteImpact, pendingImpactIn } from "../../purge/impact";
import {
  apiKeySummaryColumns,
  insertApiKey,
  toApiKeySummary,
} from "../../utils/api-key";
import { readEnvironmentStatuses } from "../../utils/environment-status";

/** The stored environment row as the contract returns it: ISO times, and the jsonb read as an object. */
function toEnvironmentDto(row: typeof environment.$inferSelect) {
  // Lenient like the ingest (`parseStored`): a stored value of another shape reads as empty.
  const ignored = ignoredAttributesSchema.safeParse(row.ignoredAttributes);
  return {
    id: row.id,
    tenantId: row.tenantId,
    projectId: row.projectId,
    name: row.name,
    slug: row.slug,
    createdAt: row.createdAt.toISOString(),
    ignoredAttributes: ignored.success ? ignored.data : {},
    deletedAt: row.deletedAt?.toISOString() ?? null,
    ledgerRetentionDays: row.ledgerRetentionDays,
  };
}

/** The tenant (always the caller's) and project an erasure acts on. */
function scopeOf(tenant: { tenantId: string }, projectId: string) {
  return { tenantId: tenant.tenantId, projectId };
}

export const projectEnvironmentsRouter = {
  environments: {
    list: os.projectEnvironments.environments.list
      .use(permission({ environment: ["read"] }))
      .handler(({ input, context, errors }) => {
        const ctx = context.tenant;
        const { projectId } = input;
        return viaH3(errors, () =>
          withTenant(
            ctx,
            async (uow) => {
              const tx = dbOf(uow);
              await assertProjectInTenant(tx, ctx.tenantId, projectId);
              const rows = await readEnvironmentStatuses(tx, ctx, projectId);
              return rows.map((row) => ({
                ...row,
                createdAt: row.createdAt.toISOString(),
              }));
            },
            { projectId, snapshot: true },
          ),
        );
      }),
    create: os.projectEnvironments.environments.create
      .use(permission({ environment: ["create"] }))
      .handler(async ({ input, context, errors }) => {
        const ctx = context.tenant;
        const { projectId, name } = input;
        const entitlements = await viaH3(errors, () =>
          getEntitlements(context.event),
        );
        const slug = slugOrThrow(name);
        try {
          const created = await viaH3(errors, () =>
            withTenant(
              ctx,
              async (uow) => {
                const tx = dbOf(uow);
                await assertProjectInTenant(tx, ctx.tenantId, projectId, {
                  lock: true,
                });
                const [row] = await tx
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
                if (!row) throw new Error("environment insert returned no row");
                return row;
              },
              { projectId },
            ),
          );
          return toEnvironmentDto(created);
        } catch (error) {
          if (isUniqueViolation(error)) {
            throw errors.CONFLICT({
              message: "An environment with this name already exists",
            });
          }
          throw error;
        }
      }),
    rename: os.projectEnvironments.environments.rename
      .use(permission({ environment: ["update"] }))
      .handler(async ({ input, context, errors }) => {
        const ctx = context.tenant;
        const { projectId, environmentId, name } = input;
        const [updated] = await viaH3(errors, () =>
          withTenant(
            ctx,
            (uow) => {
              const tx = dbOf(uow);
              return tx
                .update(environment)
                .set({ name })
                .where(
                  and(
                    eq(environment.tenantId, ctx.tenantId),
                    eq(environment.projectId, projectId),
                    eq(environment.id, environmentId),
                  ),
                )
                .returning();
            },
            { projectId },
          ),
        );
        if (!updated) {
          throw errors.NOT_FOUND({ message: "Environment not found" });
        }
        return toEnvironmentDto(updated);
      }),
    delete: os.projectEnvironments.environments.delete
      .use(permission({ environment: ["delete"] }))
      .handler(async ({ input, context, errors }) => {
        const ctx = context.tenant;
        const { purgeAfter } = await viaH3(errors, () =>
          markDeleted(
            "environment",
            {
              tenantId: ctx.tenantId,
              projectId: input.projectId,
              environmentId: input.environmentId,
            },
            ctx.userId,
          ),
        );
        return toDeleteResult(purgeAfter);
      }),
    deleteImpact: os.projectEnvironments.environments.deleteImpact
      .use(permission({ environment: ["delete"] }))
      .handler(({ input, context, errors }) => {
        const ctx = context.tenant;
        const { projectId, environmentId } = input;
        return viaH3(errors, () =>
          withTenant(
            ctx,
            (uow) => {
              const tx = dbOf(uow);
              return deleteImpact(tx, "environment", {
                tenantId: ctx.tenantId,
                projectId,
                environmentId,
              });
            },
            { projectId, snapshot: true },
          ),
        );
      }),
    pendingImpact: os.projectEnvironments.environments.pendingImpact
      .use(permission({ environment: ["delete"] }))
      .handler(({ input, context, errors }) =>
        viaH3(errors, () =>
          pendingImpactIn("environment", {
            tenantId: context.tenant.tenantId,
            projectId: input.projectId,
            environmentId: input.environmentId,
          }),
        ),
      ),
    purge: os.projectEnvironments.environments.purge
      .use(permission({ environment: ["delete"] }))
      .handler(async ({ input, context, errors }) => {
        const ctx = context.tenant;
        await viaH3(errors, () =>
          purgeNow(
            "environment",
            {
              tenantId: ctx.tenantId,
              projectId: input.projectId,
              environmentId: input.environmentId,
            },
            ctx.userId,
          ),
        );
        return { purging: true } as const;
      }),
    restore: os.projectEnvironments.environments.restore
      .use(permission({ environment: ["delete"] }))
      .handler(async ({ input, context, errors }) => {
        const ctx = context.tenant;
        await viaH3(errors, () =>
          restoreDeleted(
            "environment",
            {
              tenantId: ctx.tenantId,
              projectId: input.projectId,
              environmentId: input.environmentId,
            },
            ctx.userId,
          ),
        );
        return { restored: true } as const;
      }),
    settings: {
      get: os.projectEnvironments.environments.settings.get
        .use(permission({ environment: ["read"] }))
        .handler(async ({ input, context, errors }) => {
          const ctx = context.tenant;
          const { projectId, environmentId } = input;
          const [found] = await viaH3(errors, () =>
            withTenant(
              ctx,
              (uow) => {
                const tx = dbOf(uow);
                return tx
                  .select({
                    ledgerRetentionDays: environment.ledgerRetentionDays,
                  })
                  .from(environment)
                  .where(
                    and(
                      eq(environment.tenantId, ctx.tenantId),
                      eq(environment.projectId, projectId),
                      eq(environment.id, environmentId),
                    ),
                  );
              },
              { projectId },
            ),
          );
          if (!found) {
            throw errors.NOT_FOUND({ message: "Environment not found" });
          }
          return found;
        }),
      update: os.projectEnvironments.environments.settings.update
        .use(permission({ environment: ["update"] }))
        .handler(async ({ input, context, errors }) => {
          const ctx = context.tenant;
          const { projectId, environmentId, ...patch } = input;
          const entitlements = await viaH3(errors, () =>
            getEntitlements(context.event),
          );
          const scope = and(
            eq(environment.tenantId, ctx.tenantId),
            eq(environment.projectId, projectId),
            eq(environment.id, environmentId),
          );
          return viaH3(errors, () =>
            withTenant(
              ctx,
              async (uow) => {
                const tx = dbOf(uow);
                // 404 for a missing environment comes before the limit check.
                const [found] = await tx
                  .select({ id: environment.id })
                  .from(environment)
                  .where(scope);
                if (!found) {
                  throw errors.NOT_FOUND({ message: "Environment not found" });
                }
                checkCeiling(
                  entitlements,
                  "retention.max_days",
                  patch.ledgerRetentionDays ?? Infinity,
                );
                const [updated] = await tx
                  .update(environment)
                  .set(patch)
                  .where(scope)
                  .returning({
                    ledgerRetentionDays: environment.ledgerRetentionDays,
                  });
                if (!updated) {
                  throw errors.NOT_FOUND({ message: "Environment not found" });
                }
                return updated;
              },
              { projectId },
            ),
          );
        }),
    },
  },
  apiKeys: {
    list: os.projectEnvironments.apiKeys.list
      .use(permission({ apiKey: ["read"] }))
      .handler(async ({ input, context, errors }) => {
        const ctx = context.tenant;
        const { projectId, environmentId } = input;
        const rows = await viaH3(errors, () =>
          withEnvironment(ctx, environmentId, (uow, chain) => {
            const tx = dbOf(uow);
            // A live environment of another project is a 404 too.
            if (chain.projectId !== projectId) {
              throw errors.NOT_FOUND({ message: "Environment not found" });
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
          }),
        );
        return rows.map(toApiKeySummary);
      }),
    create: os.projectEnvironments.apiKeys.create
      .use(permission({ apiKey: ["create"] }))
      .handler(({ input, context, errors }) => {
        const ctx = context.tenant;
        const { projectId, environmentId, name } = input;
        return viaH3(errors, () =>
          withTenant(
            ctx,
            async (uow) => {
              const tx = dbOf(uow);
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
                throw errors.NOT_FOUND({ message: "Environment not found" });
              }
              return insertApiKey(tx, {
                tenantId: ctx.tenantId,
                projectId,
                environmentId,
                name,
                createdBy: ctx.userId,
              });
            },
            { projectId },
          ),
        );
      }),
    revoke: os.projectEnvironments.apiKeys.revoke
      .use(permission({ apiKey: ["revoke"] }))
      .handler(async ({ input, context, errors }) => {
        const ctx = context.tenant;
        const { projectId, environmentId, keyId } = input;
        const inEnvironment = and(
          eq(apiKey.tenantId, ctx.tenantId),
          eq(apiKey.projectId, projectId),
          eq(apiKey.environmentId, environmentId),
        );
        const [revoked] = await viaH3(errors, () =>
          withTenant(
            ctx,
            async (uow) => {
              const tx = dbOf(uow);
              const rows = await tx
                .update(apiKey)
                .set({ revokedAt: sql`now()` })
                .where(
                  and(
                    inEnvironment,
                    eq(apiKey.id, keyId),
                    isNull(apiKey.revokedAt),
                  ),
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
          ),
        );
        if (!revoked) {
          throw errors.NOT_FOUND({ message: "Active API key not found" });
        }
        return toApiKeySummary(revoked);
      }),
    rotate: os.projectEnvironments.apiKeys.rotate
      .use(permission({ apiKey: ["create"] }))
      .handler(({ input, context, errors }) => {
        const ctx = context.tenant;
        const { projectId, environmentId, keyId, name } = input;
        return viaH3(errors, () =>
          withTenant(
            ctx,
            async (uow) => {
              const tx = dbOf(uow);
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
                throw errors.NOT_FOUND({ message: "API key not found" });
              }
              if (old.revokedAt !== null || old.replacedById !== null) {
                throw errors.CONFLICT({
                  message: "API key already revoked or replaced",
                });
              }
              const created = await insertApiKey(tx, {
                tenantId: ctx.tenantId,
                projectId,
                environmentId,
                name,
                createdBy: ctx.userId,
              });
              await tx
                .update(apiKey)
                .set({ replacedById: created.id })
                .where(and(ofKey, isNull(apiKey.replacedById)));
              return created;
            },
            { projectId },
          ),
        );
      }),
  },
  endUsers: {
    search: os.projectEnvironments.endUsers.search
      .use(permission({ project: ["erase"] }))
      .handler(async ({ input, context, errors }) => {
        return endUserSearchResultSchema.parse(
          await viaH3(errors, () =>
            searchEndUser(
              scopeOf(context.tenant, input.projectId),
              input.userId,
            ),
          ),
        );
      }),
    erase: os.projectEnvironments.endUsers.erase
      .use(permission({ project: ["erase"] }))
      .handler(async ({ input, context, errors }) => {
        return endUserErasureResultSchema.parse(
          await viaH3(errors, () =>
            requestErasure(
              scopeOf(context.tenant, input.projectId),
              input.userId,
              context.tenant.userId,
            ),
          ),
        );
      }),
    cancel: os.projectEnvironments.endUsers.cancel
      .use(permission({ project: ["erase"] }))
      .handler(async ({ input, context, errors }) => {
        return endUserErasureResultSchema.parse(
          await viaH3(errors, () =>
            cancelErasure(
              scopeOf(context.tenant, input.projectId),
              input.userId,
              context.tenant.userId,
            ),
          ),
        );
      }),
    erasures: os.projectEnvironments.endUsers.erasures
      .use(permission({ project: ["erase"] }))
      .handler(async ({ input, context, errors }) =>
        pendingErasureListSchema.parse(
          await viaH3(errors, () =>
            listPendingErasures(scopeOf(context.tenant, input.projectId)),
          ),
        ),
      ),
  },
};
