/**
 * Delete of a whole organization (R5, ADR-021): the soft delete, the cancel of its pending
 * invitations and the end of every session that had it active, in one transaction. Takes the
 * database client instead of using the request's, because Better Auth hooks (`beforeDelete` of a
 * user) call it too.
 */
import { and, asc, eq, inArray, sql } from "drizzle-orm";
import type { PostgresJsDatabase } from "drizzle-orm/postgres-js";
import * as schema from "../db/schema";
import type { TenantTx } from "../utils/tenant";
import { markDeletedIn, notFoundError, type MarkedDeleted } from "./index";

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
 * already marked. Members keep their rows until the purge (an operator can still undo it within
 * the grace period) but lose access at once: every organization-scoped read checks the marker.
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
