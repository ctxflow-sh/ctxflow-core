import {
  endUserErasureResultSchema,
  endUserSearchResultSchema,
  pendingErasureListSchema,
} from "#shared/end-user-erasure";
import { toDeleteResult } from "#shared/purge";
import { ignoredAttributesSchema } from "#shared/capabilities";
import { os } from "../base";
import { viaH3 } from "../h3-bridge";
import { permission } from "../middleware";
import {
  createApiKey,
  listApiKeys,
  revokeApiKey,
  rotateApiKey,
  type ApiKeyRow,
} from "../../api-keys/api-keys.service";
import { toApiKeySummary } from "../../api-keys/api-keys.rules";
import {
  createEnvironment,
  environmentDeleteImpact,
  getEnvironmentSettings,
  listEnvironments,
  renameEnvironment,
  updateEnvironmentSettings,
  type EnvironmentRow,
} from "../../environments/environments.service";
import { getEntitlements } from "../../http/get-entitlements";
import {
  cancelErasure,
  listPendingErasures,
  requestErasure,
  searchEndUser,
} from "../../erasure/erasure.service";
import {
  markDeleted,
  pendingImpactIn,
  purgeNow,
  restoreDeleted,
} from "../../purge/purge.service";

/** The stored environment row as the contract returns it: ISO times, and the jsonb read as an object. */
function toEnvironmentDto(row: EnvironmentRow) {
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

/** A new key as the contract returns it: the summary and the secret. */
function toCreatedApiKey(created: { row: ApiKeyRow; secret: string }) {
  return { ...toApiKeySummary(created.row), secret: created.secret };
}

/** The tenant (always the caller's) and project an erasure acts on. */
function scopeOf(tenant: { tenantId: string }, projectId: string) {
  return { tenantId: tenant.tenantId, projectId };
}

export const projectEnvironmentsRouter = {
  environments: {
    list: os.projectEnvironments.environments.list
      .use(permission({ environment: ["read"] }))
      .handler(async ({ input, context }) => {
        const rows = await listEnvironments(context.tenant, input.projectId);
        return rows.map((row) => ({
          ...row,
          createdAt: row.createdAt.toISOString(),
        }));
      }),
    create: os.projectEnvironments.environments.create
      .use(permission({ environment: ["create"] }))
      .handler(async ({ input, context, errors }) => {
        const entitlements = await viaH3(errors, () =>
          getEntitlements(context.event),
        );
        return toEnvironmentDto(
          await createEnvironment(context.tenant, input, entitlements),
        );
      }),
    rename: os.projectEnvironments.environments.rename
      .use(permission({ environment: ["update"] }))
      .handler(async ({ input, context }) =>
        toEnvironmentDto(await renameEnvironment(context.tenant, input)),
      ),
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
      .handler(({ input, context, errors }) =>
        viaH3(errors, () => environmentDeleteImpact(context.tenant, input)),
      ),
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
        .handler(({ input, context }) =>
          getEnvironmentSettings(context.tenant, input),
        ),
      update: os.projectEnvironments.environments.settings.update
        .use(permission({ environment: ["update"] }))
        .handler(async ({ input, context, errors }) => {
          const entitlements = await viaH3(errors, () =>
            getEntitlements(context.event),
          );
          return updateEnvironmentSettings(context.tenant, input, entitlements);
        }),
    },
  },
  apiKeys: {
    list: os.projectEnvironments.apiKeys.list
      .use(permission({ apiKey: ["read"] }))
      .handler(async ({ input, context }) =>
        (
          await listApiKeys(
            context.tenant,
            input.projectId,
            input.environmentId,
          )
        ).map(toApiKeySummary),
      ),
    create: os.projectEnvironments.apiKeys.create
      .use(permission({ apiKey: ["create"] }))
      .handler(async ({ input, context }) =>
        toCreatedApiKey(await createApiKey(context.tenant, input)),
      ),
    revoke: os.projectEnvironments.apiKeys.revoke
      .use(permission({ apiKey: ["revoke"] }))
      .handler(async ({ input, context }) =>
        toApiKeySummary(await revokeApiKey(context.tenant, input)),
      ),
    rotate: os.projectEnvironments.apiKeys.rotate
      .use(permission({ apiKey: ["create"] }))
      .handler(async ({ input, context }) =>
        toCreatedApiKey(await rotateApiKey(context.tenant, input)),
      ),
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
