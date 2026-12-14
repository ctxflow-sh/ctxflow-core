/**
 * Soft delete of an environment, a project or an organization. The database function
 * `ctxflow_mark_deleted` does it in the caller's transaction: it sets `deleted_at` (or the
 * organization marker), revokes the API keys and writes the `requested` row of the audit. From
 * then on the row policies hide the target and the key lookup rejects its keys; `purge:sweep`
 * (`./sweep.ts`) deletes the data once the grace period has passed. `restoreDeleted` undoes it
 * with `ctxflow_cancel_deletion` while the purge has not started.
 */
import { createError } from "h3";
import { sql } from "drizzle-orm";
import { z } from "zod";
import {
  graceEnd,
  purgeNowStatusSchema,
  restoreStatusSchema,
  type PendingDeletion,
  type PurgeIds,
  type PurgeNowStatus,
  type PurgeScope,
  type RestoreStatus,
} from "#shared/purge";
import { withTenant, type TenantTx, dbOf } from "../utils/tenant";
import { kickPurgeSweep } from "./kick";

/** When the physical purge may start for something deleted now. */
export interface MarkedDeleted {
  deletedAt: Date;
  purgeAfter: Date;
}

const NOT_FOUND = {
  environment: "Environment not found",
  project: "Project not found",
  organization: "Organization not found",
} as const;

const markedRow = z.object({ at: z.coerce.date().nullable() });
const restoredRow = z.object({ status: restoreStatusSchema });
const expeditedRow = z.object({ status: purgeNowStatusSchema });

/** The ids the function takes: the project and environment are null when the scope has none. */
function argsOf(scope: PurgeScope, ids: PurgeIds[PurgeScope]) {
  const projectId = "projectId" in ids ? ids.projectId : null;
  const environmentId = "environmentId" in ids ? ids.environmentId : null;
  const needs = { environment: 2, project: 1, organization: 0 }[scope];
  const given = [projectId, environmentId].filter((id) => id !== null).length;
  if (given !== needs) {
    throw new Error(`markDeleted: ids do not match scope ${scope}`);
  }
  return { projectId, environmentId };
}

/**
 * `markDeleted` on a transaction where `app.tenant_id` is already set (`withTenant`, or
 * `organization.ts` for callers outside a request). Returns null when the live target does not
 * exist. Use it to put more writes in the same transaction as the mark.
 */
export async function markDeletedIn<S extends PurgeScope>(
  tx: TenantTx,
  scope: S,
  ids: PurgeIds[S],
  requestedBy: string,
): Promise<MarkedDeleted | null> {
  const { projectId, environmentId } = argsOf(scope, ids);
  const [row] = await tx.execute(
    sql`select ctxflow_mark_deleted(${scope}, ${ids.tenantId}, ${projectId}, ${environmentId}, ${requestedBy}) as at`,
  );
  const { at } = markedRow.parse(row);
  if (at === null) return null;
  return {
    deletedAt: at,
    purgeAfter: graceEnd(at),
  };
}

/** The 404 of a target that is missing or already deleted. */
export function notFoundError(scope: PurgeScope) {
  return createError({ statusCode: 404, statusMessage: NOT_FOUND[scope] });
}

/**
 * Marks the target deleted and returns when it becomes purgeable. `ids.tenantId` is the caller's
 * tenant (the function refuses any other). A target that is missing or already deleted is a 404.
 * Deleting a project or an organization marks every environment under it, so each one is purged
 * on its own schedule and nothing of them is readable meanwhile.
 */
export function markDeleted<S extends PurgeScope>(
  scope: S,
  ids: PurgeIds[S],
  requestedBy: string,
): Promise<MarkedDeleted> {
  return withTenant({ tenantId: ids.tenantId }, async (uow) => {
    const tx = dbOf(uow);
    const marked = await markDeletedIn(tx, scope, ids, requestedBy);
    if (marked === null) throw notFoundError(scope);
    return marked;
  });
}

const RESTORE_ERRORS: Record<
  Exclude<RestoreStatus, "restored">,
  (scope: PurgeScope) => ReturnType<typeof createError>
> = {
  forbidden: () => createError({ statusCode: 403, statusMessage: "Forbidden" }),
  not_pending: (scope) => notFoundError(scope),
  parent_deleted: (scope) =>
    createError({
      statusCode: 409,
      statusMessage:
        scope === "environment"
          ? "The project of this environment is deleted: restore the project first"
          : "The organization of this project is deleted: restore the organization first",
    }),
  purge_started: () =>
    createError({
      statusCode: 409,
      statusMessage:
        "The grace period is over or the purge has started: it cannot be undone",
    }),
};

/**
 * `restoreDeleted` on a transaction where `app.tenant_id` is already set. Returns the status of
 * `ctxflow_cancel_deletion` (`restored`, or why not) without throwing.
 */
export async function restoreDeletedIn<S extends PurgeScope>(
  tx: TenantTx,
  scope: S,
  ids: PurgeIds[S],
  cancelledBy: string,
): Promise<RestoreStatus> {
  const { projectId, environmentId } = argsOf(scope, ids);
  const [row] = await tx.execute(
    sql`select ctxflow_cancel_deletion(${scope}, ${ids.tenantId}, ${projectId}, ${environmentId}, ${cancelledBy}) as status`,
  );
  return restoredRow.parse(row).status;
}

/** Throws the HTTP error of a status that is not `restored`. */
export function assertRestored(scope: PurgeScope, status: RestoreStatus) {
  if (status !== "restored") throw RESTORE_ERRORS[status](scope);
}

/**
 * Undoes a delete in its grace period (mark, revoked keys, `cancelled` audit row); same ids as
 * `markDeleted`. 404 when not pending, 409 when the purge started or the parent is deleted. The
 * caller checks the role (the roles that may delete).
 */
export function restoreDeleted<S extends PurgeScope>(
  scope: S,
  ids: PurgeIds[S],
  cancelledBy: string,
): Promise<void> {
  return withTenant({ tenantId: ids.tenantId }, async (uow) => {
    const tx = dbOf(uow);
    assertRestored(scope, await restoreDeletedIn(tx, scope, ids, cancelledBy));
  });
}

/**
 * `purgeNow` on a transaction where `app.tenant_id` is already set: marks the pending deletion to be purged
 * now (`ctxflow_expedite_deletion`) and returns its status without throwing. Idempotent.
 */
export async function expediteDeletionIn<S extends PurgeScope>(
  tx: TenantTx,
  scope: S,
  ids: PurgeIds[S],
  expeditedBy: string,
): Promise<PurgeNowStatus> {
  const { projectId, environmentId } = argsOf(scope, ids);
  const [row] = await tx.execute(
    sql`select ctxflow_expedite_deletion(${scope}, ${ids.tenantId}, ${projectId}, ${environmentId}, ${expeditedBy}) as status`,
  );
  return expeditedRow.parse(row).status;
}

const PURGE_NOW_ERRORS: Record<
  Exclude<PurgeNowStatus, "expedited">,
  (scope: PurgeScope) => ReturnType<typeof createError>
> = {
  forbidden: RESTORE_ERRORS.forbidden,
  not_pending: RESTORE_ERRORS.not_pending,
  parent_deleted: (scope) =>
    createError({
      statusCode: 409,
      statusMessage:
        scope === "environment"
          ? "The project of this environment is deleted: delete the project now instead"
          : "The organization of this project is deleted: delete the organization now instead",
    }),
};

/** Throws the HTTP error of a status that is not `expedited`. */
export function assertExpedited(scope: PurgeScope, status: PurgeNowStatus) {
  if (status !== "expedited") throw PURGE_NOW_ERRORS[status](scope);
}

/**
 * "Delete now": marks a pending deletion to be purged without waiting for the grace period and
 * starts the sweep (`kickPurgeSweep`); the minute cron picks it up if the kick fails. Irreversible:
 * a restore answers 409 afterwards. Same ids as `markDeleted`. 404 when not pending, 409 when the
 * parent is deleted too. The caller checks the role (the roles that may delete; owner for an
 * organization, checked in the database).
 */
export async function purgeNow<S extends PurgeScope>(
  scope: S,
  ids: PurgeIds[S],
  expeditedBy: string,
): Promise<void> {
  await withTenant({ tenantId: ids.tenantId }, async (uow) => {
    const tx = dbOf(uow);
    assertExpedited(
      scope,
      await expediteDeletionIn(tx, scope, ids, expeditedBy),
    );
  });
  kickPurgeSweep();
}

const pendingRow = z.object({
  id: z.string(),
  name: z.string(),
  deleted_at: z.coerce.date(),
  purging: z.boolean(),
});

/**
 * The environments of a project, or the projects of the tenant, in their grace period whose
 * purge has not started: what `restoreDeleted` can bring back. Also the ones "Delete now" was
 * confirmed for, flagged `purging`, until they are gone.
 */
export function listPendingDeletions(
  scope: "environment" | "project",
  tenantId: string,
  projectId: string | null,
): Promise<PendingDeletion[]> {
  return withTenant({ tenantId }, async (uow) => {
    const tx = dbOf(uow);
    const rows = await tx.execute(
      sql`select id, name, deleted_at, purging from ctxflow_pending_deletions(${scope}, ${tenantId}, ${projectId})`,
    );
    return rows.map((raw) => {
      const row = pendingRow.parse(raw);
      return {
        id: row.id,
        name: row.name,
        deletedAt: row.deleted_at.toISOString(),
        purgeAfter: graceEnd(row.deleted_at).toISOString(),
        purging: row.purging,
      };
    });
  });
}
