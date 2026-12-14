import { toDeleteResult } from "#shared/purge";
import type { Project } from "#shared/contract/projects";
import { listDocuments, listChunks } from "../../catalog/catalog.service";
import * as projectRepo from "../../projects/projects.repo";
import type { ProjectRow } from "../../projects/projects.repo";
import {
  createProject,
  deleteProject,
  listDeletedEnvironments,
  projectDeleteImpact,
  projectPendingImpact,
  purgeProject,
  renameProject,
  restoreProject,
  updateProjectSettings,
} from "../../projects/projects.service";
import { withTenant } from "../../utils/tenant";
import { os } from "../base";
import { viaH3 } from "../h3-bridge";
import { permission } from "../middleware";

/** The wire form of a project row: every field the table holds, times as ISO 8601. */
function toProject(row: ProjectRow): Project {
  return {
    id: row.id,
    tenantId: row.tenantId,
    name: row.name,
    slug: row.slug,
    createdAt: row.createdAt.toISOString(),
    storeText: row.storeText,
    textRetentionDays: row.textRetentionDays,
    deletedAt: row.deletedAt?.toISOString() ?? null,
  };
}

export const projectsRouter = {
  list: os.projects.list
    .use(permission({ project: ["read"] }))
    .handler(async ({ context }) => {
      const { tenant } = context;
      const rows = await withTenant(tenant, (uow) =>
        projectRepo.list(uow, tenant.tenantId),
      );
      return rows.map(toProject);
    }),
  create: os.projects.create
    .use(permission({ project: ["create"] }))
    .handler(async ({ context, input }) =>
      toProject(await createProject(context.tenant, input.name)),
    ),
  get: os.projects.get
    .use(permission({ project: ["read"] }))
    .handler(async ({ context, input, errors }) => {
      const { tenant } = context;
      const { projectId } = input;
      const found = await withTenant(
        tenant,
        (uow) => projectRepo.find(uow, tenant.tenantId, projectId),
        { projectId },
      );
      if (!found) throw errors.NOT_FOUND({ message: "Project not found" });
      return toProject(found);
    }),
  update: os.projects.update
    .use(permission({ project: ["update"] }))
    .handler(async ({ context, input }) =>
      toProject(
        await renameProject(context.tenant, input.projectId, input.name),
      ),
    ),
  delete: os.projects.delete
    .use(permission({ project: ["delete"] }))
    .handler(async ({ context, input, errors }) => {
      const { purgeAfter } = await viaH3(errors, () =>
        deleteProject(context.tenant, input.projectId),
      );
      return toDeleteResult(purgeAfter);
    }),
  updateSettings: os.projects.updateSettings
    .use(permission({ project: ["update"] }))
    .handler(({ context, input }) => {
      const { projectId, ...patch } = input;
      return updateProjectSettings(context.tenant, projectId, patch);
    }),
  pendingImpact: os.projects.pendingImpact
    .use(permission({ project: ["delete"] }))
    .handler(({ context, input, errors }) =>
      viaH3(errors, () =>
        projectPendingImpact(context.tenant, input.projectId),
      ),
    ),
  deleteImpact: os.projects.deleteImpact
    .use(permission({ project: ["delete"] }))
    .handler(({ context, input, errors }) =>
      viaH3(errors, () => projectDeleteImpact(context.tenant, input.projectId)),
    ),
  deletedEnvironments: os.projects.deletedEnvironments
    .use(permission({ environment: ["delete"] }))
    .handler(({ context, input }) =>
      listDeletedEnvironments(context.tenant, input.projectId),
    ),
  purge: os.projects.purge
    .use(permission({ project: ["delete"] }))
    .handler(async ({ context, input, errors }) => {
      await viaH3(errors, () => purgeProject(context.tenant, input.projectId));
      return { purging: true } as const;
    }),
  restore: os.projects.restore
    .use(permission({ project: ["delete"] }))
    .handler(async ({ context, input, errors }) => {
      await viaH3(errors, () =>
        restoreProject(context.tenant, input.projectId),
      );
      return { restored: true } as const;
    }),
  catalog: {
    documents: os.projects.catalog.documents
      .use(permission({ project: ["read"] }))
      // The path parameter rides along in `input`; the catalog reads only its own fields.
      .handler(({ context, input }) =>
        listDocuments(context.tenant, input.projectId, input),
      ),
    chunks: os.projects.catalog.chunks
      .use(permission({ project: ["read"] }))
      .handler(({ context, input }) => {
        const { projectId, ...query } = input;
        return listChunks(context.tenant, projectId, query);
      }),
  },
};
