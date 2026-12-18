/**
 * Contract of the projects of the active organization: list, create, rename, text settings, the
 * delete life cycle (impact, delete, restore, "delete now") and the catalog of retrieved documents.
 * The environments of a project are in `project-environments.ts`. `GET /projects/{projectId}/export`
 * is not here: it streams a file, so it stays an h3 route.
 */
import { z } from "zod";
import { PROJECT_KINDS } from "../project-kind";
import {
  catalogChunksPageSchema,
  catalogQuerySchema,
  chunksQuerySchema,
  documentsPageSchema,
} from "../catalog";
import {
  deleteImpactSchema,
  deleteResultSchema,
  pendingDeletionSchema,
  purgeNowResultSchema,
  restoreResultSchema,
} from "../purge";
import {
  createProjectSchema,
  projectSettingsPatchSchema,
  projectSettingsSchema,
} from "../tenancy";
import { errors, keyErrors, tenantErrors } from "./errors";
import {
  idSchema,
  isoDateTime,
  noInput,
  projectParams,
  route,
} from "./conventions";

/** A project of the organization, as every project endpoint returns it. */
export const projectSchema = z.object({
  id: idSchema,
  tenantId: idSchema,
  name: z.string(),
  /** Stable identifier of the project in URLs and exports: it does not change when the project is renamed. */
  slug: z.string(),
  createdAt: isoDateTime,
  /** `demo` for the sample project of the demo agent, `standard` otherwise. */
  kind: z.enum(PROJECT_KINDS),
  /** «Store text»: content attributes are kept in `span_text`. */
  storeText: z.boolean(),
  /** Days the text is kept, from its arrival. */
  textRetentionDays: z.number().int(),
  /** Always null here: a deleted project is hidden from every read. */
  deletedAt: isoDateTime.nullable(),
});

export type Project = z.infer<typeof projectSchema>;

const projectTags = ["Projects"] as const;
const lifecycleErrors = {
  ...keyErrors,
  NOT_FOUND: errors.NOT_FOUND,
} as const;

export const projectsContract = {
  list: route({
    method: "GET",
    path: "/projects",
    operationId: "listProjects",
    tags: projectTags,
    summary: "Projects of the active organization",
    description: "Newest first.",
  })
    .meta({
      status: "done",
      audience: "public",
      scope: "project",
      mcp: {
        expose: true,
        description:
          "Start here: returns the project ids that the other tools need. Call listEnvironments with a project id to get the environment ids that every environment read needs.",
      },
    })
    .input(noInput)
    .output(z.array(projectSchema))
    .errors(keyErrors),
  create: route({
    method: "POST",
    path: "/projects",
    operationId: "createProject",
    tags: projectTags,
    summary: "Create a project with its default environments",
    description:
      "Creates the Development, Staging and Production environments with it. 409 `LIMIT_EXCEEDED` at `projects.max`; 409 `CONFLICT` when the name is in use; 403 `FORBIDDEN` when the organization is pending deletion.",
  })
    .meta({
      status: "done",
      audience: "public",
      scope: "organization",
      mcp: { expose: false },
    })
    .input(createProjectSchema)
    .output(projectSchema)
    .errors({
      ...keyErrors,
      VALIDATION: errors.VALIDATION,
      CONFLICT: errors.CONFLICT,
      LIMIT_EXCEEDED: errors.LIMIT_EXCEEDED,
    }),
  get: route({
    method: "GET",
    path: "/projects/{projectId}",
    operationId: "getProject",
    tags: projectTags,
    summary: "One project",
  })
    .meta({
      status: "done",
      audience: "public",
      scope: "project",
      mcp: { expose: false },
    })
    .input(projectParams)
    .output(projectSchema)
    .errors(lifecycleErrors),
  update: route({
    method: "PATCH",
    path: "/projects/{projectId}",
    operationId: "renameProject",
    tags: projectTags,
    summary: "Rename a project",
    description: "The slug is its stable identifier and does not change.",
  })
    .meta({
      status: "done",
      audience: "public",
      scope: "project",
      mcp: { expose: false },
    })
    .input(projectParams.extend(createProjectSchema.shape))
    .output(projectSchema)
    .errors({ ...lifecycleErrors, VALIDATION: errors.VALIDATION }),
  delete: route({
    method: "DELETE",
    path: "/projects/{projectId}",
    operationId: "deleteProject",
    tags: projectTags,
    summary: "Delete a project with its environments",
    description:
      "It disappears at once and its API keys stop working (401); its data is purged after the grace period.",
  })
    .meta({ status: "done", audience: "internal" })
    .input(projectParams)
    .output(deleteResultSchema)
    .errors(lifecycleErrors),
  updateSettings: route({
    method: "PATCH",
    path: "/projects/{projectId}/settings",
    operationId: "updateProjectSettings",
    tags: projectTags,
    summary: "Change the text settings of a project",
    description:
      "«Store text» and the retention in days. A retention above `retention.max_days` is refused with 409 `LIMIT_EXCEEDED`.",
  })
    .meta({
      status: "done",
      audience: "public",
      scope: "project",
      mcp: { expose: false },
    })
    .input(projectSettingsPatchSchema.safeExtend(projectParams.shape))
    .output(projectSettingsSchema)
    .errors({
      ...lifecycleErrors,
      VALIDATION: errors.VALIDATION,
      LIMIT_EXCEEDED: errors.LIMIT_EXCEEDED,
    }),
  pendingImpact: route({
    method: "GET",
    path: "/projects/{projectId}/pending-impact",
    operationId: "getProjectPendingImpact",
    tags: projectTags,
    summary: "What «Delete now» removes for a project pending deletion",
    description: "Counts only. Owner and admin.",
  })
    .meta({ status: "done", audience: "internal" })
    .input(projectParams)
    .output(deleteImpactSchema)
    .errors(lifecycleErrors),
  deleteImpact: route({
    method: "GET",
    path: "/projects/{projectId}/delete-impact",
    operationId: "getProjectDeleteImpact",
    tags: projectTags,
    summary: "What deleting the project removes",
    description:
      "Environments, spans (approximate), active keys and the last ingest.",
  })
    .meta({ status: "done", audience: "internal" })
    .input(projectParams)
    .output(deleteImpactSchema)
    .errors(lifecycleErrors),
  deletedEnvironments: route({
    method: "GET",
    path: "/projects/{projectId}/deleted-environments",
    operationId: "listDeletedEnvironments",
    tags: projectTags,
    summary: "Environments of the project that can still be restored",
    description: "Owner and admin.",
  })
    .meta({ status: "done", audience: "internal" })
    .input(projectParams)
    .output(z.array(pendingDeletionSchema))
    .errors(tenantErrors),
  purge: route({
    method: "POST",
    path: "/projects/{projectId}/purge",
    operationId: "purgeProjectNow",
    tags: projectTags,
    summary: "«Delete now» for a project pending deletion",
    description:
      "Marks it, and the environments deleted with it, to be purged without waiting for the grace period, and starts the purge. It cannot be undone. 404 when it is not marked deleted; 409 when its organization is deleted too. Owner and admin.",
  })
    .meta({ status: "done", audience: "internal" })
    .input(projectParams)
    .output(purgeNowResultSchema)
    .errors({ ...lifecycleErrors, CONFLICT: errors.CONFLICT }),
  restore: route({
    method: "POST",
    path: "/projects/{projectId}/restore",
    operationId: "restoreProject",
    tags: projectTags,
    summary: "Undo the delete of a project inside its grace period",
    description:
      "The project, the environments deleted with it and the API keys that the delete revoked come back. 404 when it is not marked deleted; 409 once its purge has started. Owner and admin.",
  })
    .meta({ status: "done", audience: "internal" })
    .input(projectParams)
    .output(restoreResultSchema)
    .errors({ ...lifecycleErrors, CONFLICT: errors.CONFLICT }),
  catalog: {
    documents: route({
      method: "GET",
      path: "/projects/{projectId}/catalog/documents",
      operationId: "listCatalogDocuments",
      tags: ["Catalog"],
      summary: "Documents the agents retrieved in a project",
      description:
        "Grouped by declared `source_id`, most retrieved first. Items with no `source_id` form one row with `sourceId: null`, sorted last on the last page. Only ids, versions and counts: never content.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: { expose: true },
      })
      .input(projectParams.extend(catalogQuerySchema.shape))
      .output(documentsPageSchema)
      .errors({ ...lifecycleErrors, VALIDATION: errors.VALIDATION }),
    chunks: route({
      method: "GET",
      path: "/projects/{projectId}/catalog/chunks",
      operationId: "listCatalogChunks",
      tags: ["Catalog"],
      summary: "Chunks of one document of the catalog",
      description:
        "Most retrieved first. The document is `source` (a declared `source_id`) or `unknownSource=true` for the items that declared none. Never content.",
    })
      .meta({
        status: "done",
        audience: "public",
        scope: "project",
        mcp: {
          expose: true,
          description: "Takes a `source` id from listCatalogDocuments.",
        },
      })
      .input(chunksQuerySchema.safeExtend(projectParams.shape))
      .output(catalogChunksPageSchema)
      .errors({ ...lifecycleErrors, VALIDATION: errors.VALIDATION }),
  },
};
