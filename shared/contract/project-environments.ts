/**
 * Contract of the environments of a project, their API keys, their deletion (grace period, restore,
 * purge now) and the end-user erasure of a project. Every route sits under `/projects/{projectId}`.
 */
import { z } from "zod";
import {
  endUserBodySchema,
  endUserErasureResultSchema,
  endUserSearchResultSchema,
  pendingErasureListSchema,
} from "../end-user-erasure";
import { ignoredAttributesSchema } from "../capabilities";
import { environmentRowSchema } from "../environment-status";
import {
  deleteImpactSchema,
  deleteResultSchema,
  purgeNowResultSchema,
  restoreResultSchema,
} from "../purge";
import {
  apiKeySummarySchema,
  createApiKeySchema,
  createdApiKeySchema,
  createEnvironmentSchema,
  environmentSettingsPatchSchema,
  environmentSettingsSchema,
} from "../tenancy";
import { errors, keyErrors } from "./errors";
import {
  environmentParams,
  idSchema,
  isoDateTime,
  projectParams,
  route,
} from "./conventions";

/** An environment as the create and rename routes return it (the stored row, times in ISO 8601). */
const environmentSchema = z.object({
  id: idSchema,
  tenantId: idSchema,
  projectId: idSchema,
  name: z.string(),
  slug: z.string(),
  createdAt: isoDateTime,
  /** Attributes the ingest left out, per day (`server/environments/environments.service.ts`). */
  ignoredAttributes: ignoredAttributesSchema,
  deletedAt: isoDateTime.nullable(),
  ledgerRetentionDays: z.number().int().nullable(),
});

/** Path parameters of a route of one environment of a project. */
const projectEnvironmentParams = projectParams.extend(environmentParams.shape);

/** Path parameters of a route of one API key. */
const apiKeyParams = projectEnvironmentParams.extend({ keyId: idSchema });

const envBase = "/projects/{projectId}/environments";
const envPath = `${envBase}/{environmentId}`;
const keysPath = `${envPath}/api-keys`;
const endUsersBase = "/projects/{projectId}/end-users";

const notFoundErrors = { ...keyErrors, NOT_FOUND: errors.NOT_FOUND };
const bodyErrors = { ...notFoundErrors, VALIDATION: errors.VALIDATION };
/** Input of the end-user routes: the project and the user (the body). */
const endUserInput = projectParams.extend(endUserBodySchema.shape);
/** Errors of the writes that can hit a conflict (a name in use, an erasure already pending). */
const conflictErrors = { ...bodyErrors, CONFLICT: errors.CONFLICT };

export const projectEnvironmentsContract = {
  environments: {
    list: route({
      method: "GET",
      path: envBase,
      operationId: "listEnvironments",
      tags: ["Environments"],
      summary: "Environments of a project with their ingest status",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: {
          expose: true,
          description:
            "Takes a project id from listProjects. Returns the environment ids that every environment read needs.",
        },
      })
      .input(projectParams)
      .output(z.array(environmentRowSchema))
      .errors({ ...notFoundErrors, VALIDATION: errors.VALIDATION }),
    create: route({
      method: "POST",
      path: envBase,
      operationId: "createEnvironment",
      tags: ["Environments"],
      summary: "Creates an environment",
      description:
        "The ledger retention starts at the default, capped by the plan limit. 409 when the name (slug) is in use.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(projectParams.extend(createEnvironmentSchema.shape))
      .output(environmentSchema)
      .errors(conflictErrors),
    rename: route({
      method: "PATCH",
      path: envPath,
      operationId: "renameEnvironment",
      tags: ["Environments"],
      summary: "Renames an environment",
      description: "The slug is its stable identifier and does not change.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(projectEnvironmentParams.extend(createEnvironmentSchema.shape))
      .output(environmentSchema)
      .errors(bodyErrors),
    delete: route({
      method: "DELETE",
      path: envPath,
      operationId: "deleteEnvironment",
      tags: ["Environments"],
      summary: "Deletes an environment",
      description:
        "It disappears at once and its API keys stop working; its data is purged after the grace period.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(projectEnvironmentParams)
      .output(deleteResultSchema)
      .errors({ ...bodyErrors }),
    deleteImpact: route({
      method: "GET",
      path: `${envPath}/delete-impact`,
      operationId: "getEnvironmentDeleteImpact",
      tags: ["Environments"],
      summary: "What deleting the environment removes",
    })
      .meta({ status: "done", audience: "internal" })
      .input(projectEnvironmentParams)
      .output(deleteImpactSchema)
      .errors({ ...notFoundErrors, VALIDATION: errors.VALIDATION }),
    pendingImpact: route({
      method: "GET",
      path: `${envPath}/pending-impact`,
      operationId: "getEnvironmentPendingImpact",
      tags: ["Environments"],
      summary: 'What "Delete now" removes for an environment pending deletion',
    })
      .meta({ status: "done", audience: "internal" })
      .input(projectEnvironmentParams)
      .output(deleteImpactSchema)
      .errors({ ...notFoundErrors, VALIDATION: errors.VALIDATION }),
    purge: route({
      method: "POST",
      path: `${envPath}/purge`,
      operationId: "purgeEnvironment",
      tags: ["Environments"],
      summary: "Deletes a pending environment now",
      description:
        "Marks it to be purged without waiting for the grace period. It cannot be undone. 404 when it is not marked deleted; 409 when its project is deleted too.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(projectEnvironmentParams)
      .output(purgeNowResultSchema)
      .errors({
        ...bodyErrors,
        CONFLICT: errors.CONFLICT,
      }),
    restore: route({
      method: "POST",
      path: `${envPath}/restore`,
      operationId: "restoreEnvironment",
      tags: ["Environments"],
      summary: "Undoes the delete of an environment inside its grace period",
      description:
        "It and the API keys that the delete revoked come back. 404 when it is not marked deleted; 409 when its project is deleted or once its purge has started.",
    })
      .meta({ status: "done", audience: "internal" })
      .input(projectEnvironmentParams)
      .output(restoreResultSchema)
      .errors({
        ...bodyErrors,
        CONFLICT: errors.CONFLICT,
      }),
    settings: {
      get: route({
        method: "GET",
        path: `${envPath}/settings`,
        operationId: "getEnvironmentSettings",
        tags: ["Environments"],
        summary: "Settings of an environment",
        description: "The days its ledger is kept, or null for forever.",
      })
        .meta({
          status: "done",
          audience: "public",
          scope: "project",
          mcp: { expose: false },
        })
        .input(projectEnvironmentParams)
        .output(environmentSettingsSchema)
        .errors({ ...notFoundErrors, VALIDATION: errors.VALIDATION }),
      update: route({
        method: "PATCH",
        path: `${envPath}/settings`,
        operationId: "updateEnvironmentSettings",
        tags: ["Environments"],
        summary: "Changes the settings of an environment",
        description:
          'A value above `retention.max_days` (and "forever", when that limit is set) is refused with `LIMIT_EXCEEDED`; a retention already stored above a lowered limit stays until it is changed.',
      })
        .meta({
          status: "done",
          audience: "public",
          scope: "project",
          mcp: { expose: false },
        })
        .input(
          projectEnvironmentParams.extend(environmentSettingsPatchSchema.shape),
        )
        .output(environmentSettingsSchema)
        .errors({
          ...bodyErrors,
          LIMIT_EXCEEDED: errors.LIMIT_EXCEEDED,
        }),
    },
  },
  apiKeys: {
    list: route({
      method: "GET",
      path: keysPath,
      operationId: "listApiKeys",
      tags: ["API keys"],
      summary: "API keys of an environment, newest first",
      description: "Never includes the hash.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(projectEnvironmentParams)
      .output(z.array(apiKeySummarySchema))
      .errors({ ...notFoundErrors, VALIDATION: errors.VALIDATION }),
    create: route({
      method: "POST",
      path: keysPath,
      operationId: "createApiKey",
      tags: ["API keys"],
      summary: "Creates an API key",
      description:
        "The full secret is in this response only; just its hash is stored.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(projectEnvironmentParams.extend(createApiKeySchema.shape))
      .output(createdApiKeySchema)
      .errors(bodyErrors),
    revoke: route({
      method: "POST",
      path: `${keysPath}/{keyId}/revoke`,
      operationId: "revokeApiKey",
      tags: ["API keys"],
      summary: "Revokes an API key",
      description:
        "Revoked keys stop resolving at once. When the key was the replacement of a rotation, the old key is unlinked and can be rotated again.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(apiKeyParams)
      .output(apiKeySummarySchema)
      .errors({ ...notFoundErrors, VALIDATION: errors.VALIDATION }),
    rotate: route({
      method: "POST",
      path: `${keysPath}/{keyId}/rotate`,
      operationId: "rotateApiKey",
      tags: ["API keys"],
      summary: "Rotates an API key",
      description:
        "Creates a new key in the same environment and links the old one to it; the old key keeps working until it is revoked. The full secret of the new key is in this response only. A revoked or already replaced key is a CONFLICT; a key of another environment is NOT_FOUND.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(apiKeyParams.extend(createApiKeySchema.shape))
      .output(createdApiKeySchema)
      .errors(conflictErrors),
  },
  endUsers: {
    search: route({
      method: "POST",
      path: `${endUsersBase}/search`,
      operationId: "searchEndUser",
      tags: ["End users"],
      summary: "What a project holds for one end user",
      description:
        "Per environment: traces, spans, conversations and turns, and the pending erasure of that user if there is one. Owner and admin only.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(endUserInput)
      .output(endUserSearchResultSchema)
      .errors(bodyErrors),
    erase: route({
      method: "POST",
      path: `${endUsersBase}/erase`,
      operationId: "eraseEndUser",
      tags: ["End users"],
      summary: "Requests the erasure of one end user's data",
      description:
        "The traces where the user appears are hidden and erased for good after the grace period; an owner or an admin can cancel until then.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(endUserInput)
      .output(endUserErasureResultSchema)
      .errors(conflictErrors),
    cancel: route({
      method: "POST",
      path: `${endUsersBase}/erase/cancel`,
      operationId: "cancelEndUserErasure",
      tags: ["End users"],
      summary: "Cancels the pending erasure of one end user",
      description: "Inside its grace period: the data comes back.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(endUserInput)
      .output(endUserErasureResultSchema)
      .errors(conflictErrors),
    erasures: route({
      method: "GET",
      path: `${endUsersBase}/erasures`,
      operationId: "listEndUserErasures",
      tags: ["End users"],
      summary: "Pending erasures of a project",
      description:
        "Oldest first. Owner and admin only: it lists `user.id` values.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: false },
      })
      .input(projectParams)
      .output(pendingErasureListSchema)
      .errors({ ...notFoundErrors, VALIDATION: errors.VALIDATION }),
  },
};
