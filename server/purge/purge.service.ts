/**
 * Soft delete of an environment, a project or an organization. The database function
 * `ctxflow_mark_deleted` does it in the caller's transaction: it sets `deleted_at` (or the
 * organization marker), revokes the API keys and writes the `requested` row of the audit. From
 * then on the row policies hide the target and the key lookup rejects its keys; `purge:sweep`
 * (`purgeDeleted` below) deletes the data once the grace period has passed. `restoreDeleted` undoes
 * it with `ctxflow_cancel_deletion` while the purge has not started.
 *
 * The organization flows take no database client: they run on the request's own (`withTenant`),
 * which is also the one Better Auth hooks use.
 */
import type {
  DeleteImpact,
  PendingDeletion,
  PendingOrganization,
  PurgeIds,
  PurgeScope,
} from "#shared/purge";
import { log } from "../log";
import { isLastOwnerViolation } from "../utils/db-errors";
import { deadlineReached } from "../utils/request-scope";
import { rotatedNow } from "../utils/rotated";
import { withTenant, withTenantSwitch, type Tx } from "../utils/tenant";
import { kickTask } from "../jobs/kick";
import * as purgeRepo from "./purge.repo";
import {
  assertAccountDeletable,
  assertExpedited,
  assertRestored,
  lastOwnerError,
  notFoundError,
  type AccountOrganizations,
  type MarkedDeleted,
  type PurgeSweepResult,
} from "./purge.rules";

export type { AccountOrganizations, MarkedDeleted, PurgeSweepResult };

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
    const marked = await purgeRepo.markDeleted(uow, scope, ids, requestedBy);
    if (marked === null) throw notFoundError(scope);
    return marked;
  });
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
    assertRestored(
      scope,
      await purgeRepo.restoreDeleted(uow, scope, ids, cancelledBy),
    );
  });
}

/**
 * "Delete now": marks a pending deletion to be purged without waiting for the grace period and
 * starts the sweep (`kickTask`); the next claimed run picks it up if the kick fails. Irreversible:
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
    assertExpedited(
      scope,
      await purgeRepo.expediteDeletion(uow, scope, ids, expeditedBy),
    );
  });
  kickTask("purge:sweep", true);
}

/**
 * The environments of a project, or the projects of the tenant, in their grace period whose purge
 * has not started (what `restoreDeleted` can bring back), and those flagged `purging`.
 */
export function listPendingDeletions(
  scope: "environment" | "project",
  tenantId: string,
  projectId: string | null,
): Promise<PendingDeletion[]> {
  return withTenant({ tenantId }, (uow) =>
    purgeRepo.listPendingDeletions(uow, scope, tenantId, projectId),
  );
}

/** `pendingImpact` of a project or an environment of the caller's tenant, in its own read-only transaction. */
export function pendingImpactIn(
  scope: "project" | "environment",
  ids: PurgeIds["project"] | PurgeIds["environment"],
): Promise<DeleteImpact> {
  return withTenant(
    ids,
    (uow) => purgeRepo.pendingImpact(uow, scope, ids, null),
    {
      snapshot: true,
    },
  );
}

/**
 * Marks the organization deleted, cancels its pending invitations and moves every session that
 * had it active to the next live organization of its user (or none). 404 when it is missing or
 * already marked. Members keep their rows until the purge (`restoreOrganization` can still undo it
 * within the grace period) but lose access at once: every organization-scoped read checks the marker.
 * `uow` must have `app.tenant_id` set to the organization (`withTenant`, or `enter` of `withTenantSwitch` inside the
 * account delete).
 */
async function deleteOrganizationIn(
  uow: Tx,
  organizationId: string,
  requestedBy: string,
): Promise<MarkedDeleted> {
  const marked = await purgeRepo.markDeleted(
    uow,
    "organization",
    { tenantId: organizationId },
    requestedBy,
  );
  if (marked === null) throw notFoundError("organization");
  await purgeRepo.cancelInvitations(uow, organizationId);
  // Each affected session moves to its user's oldest live organization (the rule of
  // `session.create.before`), or to none.
  const affected = await purgeRepo.sessionsActiveIn(uow, organizationId);
  const userIds = [...new Set(affected.map((s) => s.userId))];
  const next = new Map<string, string>();
  if (userIds.length > 0) {
    for (const m of await purgeRepo.liveMemberships(uow, userIds)) {
      if (!next.has(m.userId)) next.set(m.userId, m.organizationId);
    }
  }
  for (const s of affected) {
    await purgeRepo.setActiveOrganization(
      uow,
      s.id,
      next.get(s.userId) ?? null,
    );
  }
  return marked;
}

/** `deleteOrganizationIn` in its own transaction, for callers outside a request. */
export function deleteOrganization(
  organizationId: string,
  requestedBy: string,
): Promise<MarkedDeleted> {
  return withTenant({ tenantId: organizationId }, (uow) =>
    deleteOrganizationIn(uow, organizationId, requestedBy),
  );
}

/**
 * Undoes the delete of an organization inside its grace period (`restoreDeleted` for an
 * organization the session may not have active, since a deleted one never is). Removes the
 * marker and gives back the projects, environments and API keys that the delete took. What it
 * did besides is not undone: the cancelled invitations stay cancelled and the sessions stay on
 * the organization they moved to (a member switches back with `set-active`). 404 when the
 * organization is not marked deleted; 409 once its purge has started. 403 unless `cancelledBy` is
 * an owner (checked in the database, in the same transaction).
 */
export async function restoreOrganization(
  organizationId: string,
  cancelledBy: string,
): Promise<void> {
  const status = await withTenant({ tenantId: organizationId }, (uow) =>
    purgeRepo.restoreDeleted(
      uow,
      "organization",
      { tenantId: organizationId },
      cancelledBy,
    ),
  );
  assertRestored("organization", status);
}

/**
 * "Delete now" for an organization pending deletion (`purgeNow` for an organization the session
 * may not have active). 404 when it is not marked deleted; 403 unless `expeditedBy` is an owner
 * (checked in the database, in the same transaction). Starts the sweep; irreversible.
 */
export async function purgeOrganizationNow(
  organizationId: string,
  expeditedBy: string,
): Promise<void> {
  const status = await withTenant({ tenantId: organizationId }, (uow) =>
    purgeRepo.expediteDeletion(
      uow,
      "organization",
      { tenantId: organizationId },
      expeditedBy,
    ),
  );
  assertExpedited("organization", status);
  kickTask("purge:sweep", true);
}

/**
 * What "Delete now" takes with an organization that is pending deletion, with its members by role
 * (`pendingImpact`). 404 when it is not pending (or the user is not a member), 403 unless `userId`
 * is an owner (checked in the database).
 */
export function pendingOrganizationImpact(
  organizationId: string,
  userId: string,
): Promise<DeleteImpact> {
  return withTenant({ tenantId: organizationId }, (uow) =>
    purgeRepo.pendingImpact(
      uow,
      "organization",
      { tenantId: organizationId },
      userId,
    ),
  );
}

/** The organizations of a user, as owner, in their grace period: what `restoreOrganization` can bring back. */
export function listPendingOrganizations(
  userId: string,
): Promise<PendingOrganization[]> {
  return purgeRepo.listPendingOrganizations(userId);
}

/** Organizations of `userId` (not already marked deleted) sorted into those that go and those that block. */
export function accountOrganizations(
  userId: string,
): Promise<AccountOrganizations> {
  return purgeRepo.accountOrganizations(userId);
}

/**
 * The sole-owner check and the delete of the organizations the user is alone in (before the user row
 * goes). One transaction: the user's organizations are locked (the order `member_keep_owner` also
 * uses, by id), the sole-owner rule is checked again under the lock, and either every sole-member organization is
 * marked or none. Better Auth deletes the user row afterwards in its own transaction, so a failure
 * there leaves those organizations marked (see README, Members). The sole-owner refusal is a
 * `DomainError` (CONFLICT); the Better Auth hook turns it into its own error.
 */
export async function prepareAccountDelete(userId: string): Promise<void> {
  try {
    await withTenantSwitch(async (uow, enter) => {
      await purgeRepo.lockOrganizationsOf(uow, userId);
      const found = await purgeRepo.accountOrganizationsIn(uow, userId);
      assertAccountDeletable(found);
      for (const org of found.alone) {
        // One transaction for several tenants: `withTenant` cannot nest, so the tenant is set here.
        await enter(org.id);
        await deleteOrganizationIn(uow, org.id, userId);
      }
    });
  } catch (error) {
    if (isLastOwnerViolation(error)) throw lastOwnerError();
    throw error;
  }
}

/** Rows one step deletes at most. */
const PURGE_BATCH = 1000;
/** Steps one run takes at most: a big backlog goes on at the next runs. */
const MAX_STEPS_PER_RUN = 200;
/** Items (environments, projects, organizations) listed per run. */
const DUE_LIMIT = 100;

/**
 * Physical purge of what was deleted more than the grace period ago. No cross-tenant read of the
 * app role: the database lists what is due and does each step itself, through two SECURITY DEFINER
 * functions owned by `ctxflow_purger` (migration 0075). A step locks the chain and deletes at most
 * `PURGE_BATCH` rows, so a big environment takes many short transactions, across runs. The run is
 * bounded by the Workers deadline and by a batch budget, and starts at an item that rotates every
 * minute so a cut run never starves the rest. Run by the task `purge:sweep`.
 */
export async function purgeDeleted(): Promise<PurgeSweepResult> {
  const result: PurgeSweepResult = {
    due: 0,
    steps: 0,
    rows: 0,
    finished: 0,
    failed: 0,
  };
  const due = await purgeRepo.listDue(DUE_LIMIT);
  result.due = due.length;
  for (const d of rotatedNow(due)) {
    try {
      let done = false;
      while (!done && !deadlineReached() && result.steps < MAX_STEPS_PER_RUN) {
        result.steps += 1;
        const s = await purgeRepo.purgeStep(d, PURGE_BATCH);
        result.rows += s.rows;
        done = s.finished;
      }
      if (done) result.finished += 1;
    } catch (error) {
      result.failed += 1;
      log.error(
        "purge.sweep_failed",
        {
          scope: d.scope,
          tenantId: d.tenantId,
          projectId: d.projectId,
          environmentId: d.environmentId,
        },
        error,
      );
    }
    if (deadlineReached() || result.steps >= MAX_STEPS_PER_RUN) break;
  }
  return result;
}
