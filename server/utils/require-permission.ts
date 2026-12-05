import { and, eq, sql } from "drizzle-orm";
import type { H3Event } from "h3";
import {
  parseOrgRole,
  roles,
  type OrgRole,
  type statement,
} from "#shared/access";
import { member, session as sessionTable } from "../db/schema";
import { requireSession } from "./require-session";

type Statement = typeof statement;
export type Permissions = {
  [K in keyof Statement]?: Statement[K][number][];
};

export interface TenantContext {
  userId: string;
  /** Active organization of the session: the tenant of every query. Never read from the client. */
  tenantId: string;
  /** Role of the user in `tenantId`, read from the same snapshot that authorized the request. */
  role: OrgRole;
}

/**
 * Returns the caller's user, tenant and role, or throws 401 (no session),
 * 409 (no active organization) or 403 (not a member of the active organization,
 * or the role lacks the permissions). The tenant is read once from the session
 * and the role comes from the membership row of that very tenant, so a
 * concurrent switch of the active organization cannot mix them.
 * A user who is no longer a member gets the active organization cleared.
 */
export async function requirePermission(
  event: H3Event,
  permissions: Permissions,
): Promise<TenantContext> {
  const { session, user } = await requireSession(event);
  const tenantId = session.activeOrganizationId;
  if (!tenantId) {
    throw createError({
      statusCode: 409,
      statusMessage: "No active organization",
    });
  }
  const db = useDb();
  const [row] = await db
    .select({
      role: member.role,
      deleted: sql<boolean>`ctxflow_organization_deleted(${member.organizationId})`,
    })
    .from(member)
    .where(
      and(eq(member.userId, user.id), eq(member.organizationId, tenantId)),
    );
  if (!row || row.deleted) {
    // Removed from the organization, or the organization was deleted (purged after the grace
    // period): drop it from the session so the UI re-onboards.
    await db
      .update(sessionTable)
      .set({ activeOrganizationId: null })
      .where(
        and(
          eq(sessionTable.id, session.id),
          eq(sessionTable.activeOrganizationId, tenantId),
        ),
      );
    throw createError({
      statusCode: 403,
      statusMessage: row
        ? "This organization was deleted"
        : "Not a member of the active organization",
    });
  }
  const role = parseOrgRole(row.role);
  if (role === null || !roles[role].authorize(permissions).success) {
    throw createError({ statusCode: 403, statusMessage: "Forbidden" });
  }
  return { userId: user.id, tenantId, role };
}
