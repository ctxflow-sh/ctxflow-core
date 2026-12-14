import { createError } from "h3";
import type { H3Event } from "h3";
import { parseOrgRole, roles, type Permissions } from "#shared/access";
import { clearActiveOrganization, findMembership } from "../auth/members.repo";
import type { TenantContext } from "../utils/tenant-context";
import { requireSession, type AuthSession } from "./require-session";

/**
 * Returns the caller's user, tenant and role, or throws 401 (no session),
 * 409 (no active organization) or 403 (not a member of the active organization). The tenant is read once from the session
 * and the role comes from the membership row of that very tenant, so a
 * concurrent switch of the active organization cannot mix them.
 * A user who is no longer a member gets the active organization cleared. `loaded` is the session
 * the caller already read, to avoid reading it twice.
 */
export async function requireTenant(
  event: H3Event,
  loaded?: AuthSession,
): Promise<TenantContext> {
  const { session, user } = loaded ?? (await requireSession(event));
  const tenantId = session.activeOrganizationId;
  if (!tenantId) {
    throw createError({
      statusCode: 409,
      statusMessage: "No active organization",
      // The marker the oRPC bridge (server/orpc/h3-bridge.ts) maps to NO_ACTIVE_ORGANIZATION.
      data: { code: "no_active_organization" },
    });
  }
  const row = await findMembership(user.id, tenantId);
  if (!row || row.deleted) {
    // Removed from the organization, or the organization was deleted (purged after the grace
    // period): drop it from the session so the UI re-onboards.
    await clearActiveOrganization(session.id, tenantId);
    throw createError({
      statusCode: 403,
      statusMessage: row
        ? "This organization was deleted"
        : "Not a member of the active organization",
    });
  }
  const role = parseOrgRole(row.role);
  if (role === null) {
    throw createError({ statusCode: 403, statusMessage: "Forbidden" });
  }
  return { userId: user.id, tenantId, role };
}

/** `requireTenant` plus the permissions check: 403 when the role lacks them. */
export async function requirePermission(
  event: H3Event,
  permissions: Permissions,
): Promise<TenantContext> {
  const ctx = await requireTenant(event);
  if (!roles[ctx.role].authorize(permissions).success) {
    throw createError({ statusCode: 403, statusMessage: "Forbidden" });
  }
  return ctx;
}
