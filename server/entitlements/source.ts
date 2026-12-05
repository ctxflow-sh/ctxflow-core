import type { H3Event } from "h3";
import type { GrantedEntitlements } from "#shared/entitlements";

/** The one seam for grants from outside the instance configuration; null (plan `free`) today. */
export function grantedEntitlements(
  _event: H3Event,
  _tenantId: string | null,
): Promise<GrantedEntitlements | null> {
  return Promise.resolve(null);
}
