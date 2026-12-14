import type { H3Event } from "h3";
import { parseOrgRole, roles, type Permissions } from "#shared/access";
import { domainError, forbidden } from "../errors";
import { clearActiveOrganization, findMembership } from "../auth/auth.repo";
import type { TenantContext } from "../utils/tenant-context";
import { presentedCredential, requireCredential } from "./require-credential";
import { requireSession, type AuthSession } from "./require-session";

/**
 * Returns the caller's user, tenant and role, or throws a `DomainError`: UNAUTHORIZED (no session),
 * NO_ACTIVE_ORGANIZATION or FORBIDDEN (not a member of the active organization). The tenant is read once from the session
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
    throw domainError("NO_ACTIVE_ORGANIZATION");
  }
  const row = await findMembership(user.id, tenantId);
  if (!row || row.deleted) {
    // Removed from the organization, or the organization was deleted (purged after the grace
    // period): drop it from the session so the UI re-onboards.
    await clearActiveOrganization(session.id, tenantId);
    throw forbidden(
      row
        ? "This organization was deleted"
        : "Not a member of the active organization",
    );
  }
  const role = parseOrgRole(row.role);
  if (role === null) {
    throw forbidden();
  }
  return { actor: { kind: "user", userId: user.id }, tenantId, role };
}

/** Who a request is, and how it proved it: a session cookie, or a service key or personal token (`Authorization: Bearer`). */
export interface Caller {
  tenant: TenantContext;
  /** `key` for a service key or a personal token; only the procedures meant for the public API accept it. */
  credential: "session" | "key";
}

/**
 * The one place that tells who calls a route of the API. A request with `Authorization: Bearer
 * ctxs_...|ctxp_...` is a key (checked on every request: `requireCredential`); anything else takes
 * the cookie path (`requireTenant`), unchanged. A key and a cookie together: the key wins.
 */
async function requireCaller(event: H3Event): Promise<Caller> {
  const presented = presentedCredential(event);
  if (presented !== undefined) {
    return {
      tenant: await requireCredential(event, presented),
      credential: "key",
    };
  }
  return { tenant: await requireTenant(event), credential: "session" };
}

/** `requireTenant` (the session only, never a key) plus the permissions check: for page routes. */
export async function requireSessionPermission(
  event: H3Event,
  permissions: Permissions,
): Promise<TenantContext> {
  const ctx = await requireTenant(event);
  if (!roles[ctx.role].authorize(permissions).success) throw forbidden();
  return ctx;
}

/** `requireCaller` plus the permissions check: FORBIDDEN when the role lacks them. */
export async function requireCallerPermission(
  event: H3Event,
  permissions: Permissions,
): Promise<Caller> {
  const caller = await requireCaller(event);
  if (!roles[caller.tenant.role].authorize(permissions).success) {
    throw forbidden();
  }
  return caller;
}

/** The tenant of `requireCallerPermission`, for routes that do not care how the caller proved who it is. */
export async function requirePermission(
  event: H3Event,
  permissions: Permissions,
): Promise<TenantContext> {
  return (await requireCallerPermission(event, permissions)).tenant;
}
