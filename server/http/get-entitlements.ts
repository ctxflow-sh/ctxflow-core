import type { H3Event } from "h3";
import { entitlementsFor, type Entitlements } from "../entitlements/resolve";
import { requireTenant } from "./require-permission";
import { requireSession } from "./require-session";

/** Entitlements of a request, from its session only (a key never gets here: use `entitlementsFor(tenant.tenantId)` after `permission()`): UNAUTHORIZED without a session; an active organization is always membership-checked. */
export async function getEntitlements(event: H3Event): Promise<Entitlements> {
  const auth = await requireSession(event);
  const tenantId = auth.session.activeOrganizationId
    ? (await requireTenant(event, auth)).tenantId
    : null;
  return entitlementsFor(tenantId);
}
