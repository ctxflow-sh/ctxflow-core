import { DEFAULT_TEXT_RETENTION_DAYS } from "#shared/tenancy";
import type { ProjectKind } from "#shared/project-kind";
import type { DeleteImpact, PendingDeletion } from "#shared/purge";
import {
  capToLimit,
  checkCeiling,
  checkLimit,
  entitlementsFor,
} from "../entitlements/resolve";
import { forbidden, notFound } from "../errors";
import {
  listPendingDeletions,
  markDeleted,
  purgeNow,
  restoreDeleted,
  pendingImpactIn,
  type MarkedDeleted,
} from "../purge/purge.service";
import { defaultLedgerRetentionDays } from "../utils/ledger-retention";
import { slugOrThrow } from "../utils/slug";
import { auditRef, type TenantContext } from "../utils/tenant-context";
import { withTenant } from "../utils/tenant";
import * as projectRepo from "./projects.repo";
import type { ProjectRow, ProjectSettings } from "./projects.repo";
import { defaultEnvironments } from "./projects.rules";

const NOT_FOUND = "Project not found";

/**
 * Creates a project with its default environments, in one transaction. Existing projects stay when
 * the limit is lowered; only a new one is refused. Concurrent creations are serialized so that they
 * cannot all read the same count.
 */
export async function createProject(
  ctx: TenantContext,
  name: string,
  kind: ProjectKind = "standard",
): Promise<ProjectRow> {
  // A key limited to a project cannot make another one.
  if (ctx.projectId !== undefined) throw forbidden();
  const { tenantId } = ctx;
  const slug = slugOrThrow(name);
  const entitlements = await entitlementsFor(tenantId);
  return withTenant(ctx, async (uow) => {
    await projectRepo.lockOrganizationShared(uow, tenantId);
    if (await projectRepo.isOrganizationDeleted(uow, tenantId)) {
      throw forbidden("This organization was deleted");
    }
    await projectRepo.lockByLimit(uow, entitlements, tenantId);
    checkLimit(
      entitlements,
      "projects.max",
      await projectRepo.countLiveAndPending(uow, tenantId),
    );
    const inserted = await projectRepo.insert(uow, {
      id: crypto.randomUUID(),
      tenantId,
      name,
      slug,
      kind,
      textRetentionDays: capToLimit(
        entitlements,
        "retention.max_days",
        DEFAULT_TEXT_RETENTION_DAYS,
      ),
    });
    await projectRepo.insertEnvironments(
      uow,
      defaultEnvironments(
        tenantId,
        inserted.id,
        capToLimit(
          entitlements,
          "retention.max_days",
          defaultLedgerRetentionDays(),
        ),
        Date.now(),
      ),
    );
    return inserted;
  });
}

/** Renames a project. */
export async function renameProject(
  ctx: TenantContext,
  projectId: string,
  name: string,
): Promise<ProjectRow> {
  const updated = await withTenant(
    ctx,
    (uow) => projectRepo.rename(uow, ctx.tenantId, projectId, name),
    { projectId },
  );
  if (!updated) throw notFound(NOT_FOUND);
  return updated;
}

/** Changes the text settings of a project; a retention above the plan ceiling is refused. */
export async function updateProjectSettings(
  ctx: TenantContext,
  projectId: string,
  patch: { storeText?: boolean; textRetentionDays?: number },
): Promise<ProjectSettings> {
  const entitlements = await entitlementsFor(ctx.tenantId);
  return withTenant(
    ctx,
    async (uow) => {
      // 404 for a missing project comes before the limit check.
      if (!(await projectRepo.exists(uow, ctx.tenantId, projectId))) {
        throw notFound(NOT_FOUND);
      }
      if (patch.textRetentionDays !== undefined) {
        checkCeiling(
          entitlements,
          "retention.max_days",
          patch.textRetentionDays,
        );
      }
      const updated = await projectRepo.updateSettings(
        uow,
        ctx.tenantId,
        projectId,
        patch,
      );
      if (!updated) throw notFound(NOT_FOUND);
      return updated;
    },
    { projectId },
  );
}

/** Puts the project in its grace period. */
export function deleteProject(
  ctx: TenantContext,
  projectId: string,
): Promise<MarkedDeleted> {
  return markDeleted(
    "project",
    { tenantId: ctx.tenantId, projectId },
    auditRef(ctx),
  );
}

/** Deletes a project in its grace period now; irreversible. */
export function purgeProject(
  ctx: TenantContext,
  projectId: string,
): Promise<void> {
  return purgeNow(
    "project",
    { tenantId: ctx.tenantId, projectId },
    auditRef(ctx),
  );
}

/** Brings back a project in its grace period. */
export function restoreProject(
  ctx: TenantContext,
  projectId: string,
): Promise<void> {
  return restoreDeleted(
    "project",
    { tenantId: ctx.tenantId, projectId },
    auditRef(ctx),
  );
}

/** What deleting the project takes with it, read in one consistent snapshot. */
export function projectDeleteImpact(
  ctx: TenantContext,
  projectId: string,
): Promise<DeleteImpact> {
  return withTenant(
    ctx,
    (uow) =>
      projectRepo.projectDeleteImpact(uow, {
        tenantId: ctx.tenantId,
        projectId,
      }),
    { projectId, snapshot: true },
  );
}

/** What restoring or purging the project of the grace period involves. */
export function projectPendingImpact(
  ctx: TenantContext,
  projectId: string,
): ReturnType<typeof pendingImpactIn> {
  return pendingImpactIn("project", { tenantId: ctx.tenantId, projectId });
}

/** The environments of a project in their grace period. */
export function listDeletedEnvironments(
  ctx: TenantContext,
  projectId: string,
): Promise<PendingDeletion[]> {
  return listPendingDeletions("environment", ctx.tenantId, projectId);
}
