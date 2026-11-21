import type { H3Event } from "h3";
import type { statement } from "../../shared/access";
import { requireSession, type AuthSession } from "./require-session";

type Statement = typeof statement;
export type Permissions = {
  [K in keyof Statement]?: Statement[K][number][];
};

export interface TenantContext {
  session: AuthSession;
  /** Active organization of the session: the tenant of every query. Never read from the client. */
  tenantId: string;
}

/**
 * Returns the session and its active organization, or throws 401 (no session),
 * 409 (no active organization) or 403 (the member's role lacks the permissions).
 */
export async function requirePermission(
  event: H3Event,
  permissions: Permissions,
): Promise<TenantContext> {
  const session = await requireSession(event);
  const tenantId = session.session.activeOrganizationId;
  if (!tenantId) {
    throw createError({
      statusCode: 409,
      statusMessage: "No active organization",
    });
  }
  const { success } = await useAuth().api.hasPermission({
    headers: event.headers,
    body: { permissions },
  });
  if (!success) {
    throw createError({ statusCode: 403, statusMessage: "Forbidden" });
  }
  return { session, tenantId };
}
