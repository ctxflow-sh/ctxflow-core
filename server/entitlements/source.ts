import type { H3Event } from "h3";

/** Plan, features and limits an outside source grants to a request. */
export interface GrantedEntitlements {
  plan: string;
  /** Feature names; the resolver keeps only the ones this build knows. */
  features: readonly string[];
  /** Limit values by `LimitName`; the resolver keeps only known names. */
  limits: Readonly<Record<string, number>>;
}

/**
 * The one seam where entitlements can come from outside the instance configuration. It runs after
 * the session and the membership of the request are checked, and returns what the request is
 * granted, or null for nothing: the plan is then `free`. It returns null today.
 */
export function grantedEntitlements(
  _event: H3Event,
  _tenantId: string | null,
): Promise<GrantedEntitlements | null> {
  return Promise.resolve(null);
}
