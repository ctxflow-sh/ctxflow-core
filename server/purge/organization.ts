/**
 * Delete of a whole organization: the soft delete, the cancel of its pending
 * invitations and the end of every session that had it active, in one transaction. Takes the
 * database client instead of using the request's, because Better Auth hooks (`beforeDelete` of a
 * user) call it too.
 */
import { and, asc, eq, inArray, sql } from "drizzle-orm";
import { z } from "zod";
import type { PostgresJsDatabase } from "drizzle-orm/postgres-js";
import * as schema from "../db/schema";
import type { TenantTx } from "../utils/tenant";
import {
  graceEnd,
  type DeleteImpact,
  type PendingOrganization,
  type PurgeNowStatus,
  type RestoreStatus,
} from "#shared/purge";
import {
  assertExpedited,
  assertRestored,
  expediteDeletionIn,
  markDeletedIn,
  notFoundError,
  restoreDeletedIn,
  type MarkedDeleted,
} from "./index";
import { pendingImpact } from "./impact";
import { kickPurgeSweep } from "./kick";

type Db = PostgresJsDatabase<typeof schema>;

/** `deleteOrganizationIn` in its own transaction, for callers outside a request. */
export async function deleteOrganization(
  db: Db,
  organizationId: string,
  requestedBy: string,
): Promise<MarkedDeleted> {
  return db.transaction((tx) =>
    deleteOrganizationIn(tx, organizationId, requestedBy),
  );
}

/**
 * Marks the organization deleted, cancels its pending invitations and moves every session that
 * had it active to the next live organization of its user (or none). 404 when it is missing or
 * already marked. Members keep their rows until the purge (`restoreOrganization` can still undo it
 * within the grace period) but lose access at once: every organization-scoped read checks the marker.
 * Sets `app.tenant_id` itself, in the caller's transaction.
 */
export async function deleteOrganizationIn(
  tx: TenantTx,
  organizationId: string,
  requestedBy: string,
): Promise<MarkedDeleted> {
  await tx.execute(
    sql`select set_config('app.tenant_id', ${organizationId}, true)`,
  );
  const marked = await markDeletedIn(
    tx,
    "organization",
    { tenantId: organizationId },
    requestedBy,
  );
  if (marked === null) throw notFoundError("organization");
  await tx
    .update(schema.invitation)
    .set({ status: "canceled" })
    .where(
      and(
        eq(schema.invitation.organizationId, organizationId),
        eq(schema.invitation.status, "pending"),
      ),
    );
  // Each affected session moves to its user's oldest live organization (the rule of
  // `session.create.before`), or to none.
  const affected = await tx
    .select({ id: schema.session.id, userId: schema.session.userId })
    .from(schema.session)
    .where(eq(schema.session.activeOrganizationId, organizationId));
  const userIds = [...new Set(affected.map((s) => s.userId))];
  const next = new Map<string, string>();
  if (userIds.length > 0) {
    const memberships = await tx
      .select({
        userId: schema.member.userId,
        organizationId: schema.member.organizationId,
      })
      .from(schema.member)
      .where(
        and(
          inArray(schema.member.userId, userIds),
          sql`not ctxflow_organization_deleted(${schema.member.organizationId})`,
        ),
      )
      .orderBy(asc(schema.member.createdAt));
    for (const m of memberships) {
      if (!next.has(m.userId)) next.set(m.userId, m.organizationId);
    }
  }
  for (const s of affected) {
    await tx
      .update(schema.session)
      .set({ activeOrganizationId: next.get(s.userId) ?? null })
      .where(eq(schema.session.id, s.id));
  }
  return marked;
}

/** Runs `fn` in a transaction with `app.tenant_id` set to an organization the session may not have active. */
function inOrganization<T>(
  db: Db,
  organizationId: string,
  fn: (tx: TenantTx) => Promise<T>,
): Promise<T> {
  return db.transaction(async (tx) => {
    await tx.execute(
      sql`select set_config('app.tenant_id', ${organizationId}, true)`,
    );
    return fn(tx);
  });
}

/**
 * Undoes the delete of an organization inside its grace period (`restoreDeleted` for an
 * organization the session may not have active, since a deleted one never is). Removes the
 * marker and gives back the projects, environments and API keys that the delete took. What it
 * did besides is not undone: the cancelled invitations stay cancelled and the sessions stay on
 * the organization they moved to (a member switches back with `set-active`). Sets
 * `app.tenant_id` itself. 404 when the organization is not marked deleted; 409 once its purge
 * has started. 403 unless `cancelledBy` is an owner (checked in the database, in the same transaction).
 */
export async function restoreOrganization(
  db: Db,
  organizationId: string,
  cancelledBy: string,
): Promise<void> {
  const status: RestoreStatus = await inOrganization(db, organizationId, (tx) =>
    restoreDeletedIn(
      tx,
      "organization",
      { tenantId: organizationId },
      cancelledBy,
    ),
  );
  assertRestored("organization", status);
}

/**
 * "Delete now" for an organization pending deletion (`purgeNow` for an organization the session
 * may not have active). Sets `app.tenant_id` itself. 404 when it is not marked deleted; 403
 * unless `expeditedBy` is an owner (checked in the database, in the same transaction). Starts the
 * sweep; irreversible.
 */
export async function purgeOrganizationNow(
  db: Db,
  organizationId: string,
  expeditedBy: string,
): Promise<void> {
  const status: PurgeNowStatus = await inOrganization(
    db,
    organizationId,
    (tx) =>
      expediteDeletionIn(
        tx,
        "organization",
        { tenantId: organizationId },
        expeditedBy,
      ),
  );
  assertExpedited("organization", status);
  kickPurgeSweep();
}

/**
 * What "Delete now" takes with an organization that is pending deletion, with its members by role
 * (`pendingImpact`). Sets `app.tenant_id` itself. 404 when it is not pending (or the user is not a
 * member), 403 unless `userId` is an owner (checked in the database).
 */
export function pendingOrganizationImpact(
  db: Db,
  organizationId: string,
  userId: string,
): Promise<DeleteImpact> {
  return inOrganization(db, organizationId, (tx) =>
    pendingImpact(tx, "organization", { tenantId: organizationId }, userId),
  );
}

const pendingRow = z.object({
  id: z.string(),
  name: z.string(),
  requested_at: z.coerce.date(),
  purging: z.boolean(),
});

/**
 * The organizations of a user, as owner, that are in their grace period with the purge not
 * started: what `restoreOrganization` can bring back.
 */
export async function listPendingOrganizations(
  db: Db,
  userId: string,
): Promise<PendingOrganization[]> {
  const rows = await db.execute(
    sql`select id, name, requested_at, purging from ctxflow_pending_organizations(${userId})`,
  );
  return rows.map((raw) => {
    const row = pendingRow.parse(raw);
    return {
      id: row.id,
      name: row.name,
      requestedAt: row.requested_at.toISOString(),
      purgeAfter: graceEnd(row.requested_at).toISOString(),
      purging: row.purging,
    };
  });
}
