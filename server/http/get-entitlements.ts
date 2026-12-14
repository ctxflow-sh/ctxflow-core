import type { H3Event } from "h3";
import { entitlementsFor, type Entitlements } from "../entitlements/resolve";
import { presentedCredential } from "./require-credential";
import { requireCaller, requireTenant } from "./require-permission";
import { requireSession } from "./require-session";

/** Entitlements of a request: UNAUTHORIZED without a session or a valid key; an active organization is always membership-checked. */
export async function getEntitlements(event: H3Event): Promise<Entitlements> {
  if (presentedCredential(event) !== undefined) {
    return entitlementsFor((await requireCaller(event)).tenant.tenantId);
  }
  const auth = await requireSession(event);
  const tenantId = auth.session.activeOrganizationId
    ? (await requireTenant(event, auth)).tenantId
    : null;
  return entitlementsFor(tenantId);
}
