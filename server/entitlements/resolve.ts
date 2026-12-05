import type { H3Event } from "h3";
import { LIMIT_NAMES, getLimit as namedLimit } from "../limits/get-limit";
import { requireSession } from "../utils/require-session";
import { requireTenant } from "../utils/require-permission";
import { activeFeatures } from "./catalog";
import { grantedEntitlements } from "./source";

/** What a request may use. */
export interface Entitlements {
  plan: string;
  /** Names of the paid features that are on; only names this build knows. */
  features: readonly string[];
  /** Limit values by name; a name that is absent has no limit. */
  limits: Readonly<Record<string, number>>;
}

/** The limits of the instance configuration: every named limit that has a value. */
function configuredLimits(): Record<string, number> {
  const limits: Record<string, number> = {};
  for (const name of LIMIT_NAMES) {
    const value = namedLimit(name, { onInvalid: "unset" });
    if (value !== null) limits[name] = value;
  }
  return limits;
}

/** The `free` plan: no paid features, and the named limits of the configuration. */
function freePlan(): Entitlements {
  return { plan: "free", features: [], limits: configuredLimits() };
}

/**
 * Entitlements of a request. The session is read first (401); a session with an active
 * organization is always membership-checked (`requireTenant`: 409 or 403), on every path, so a
 * removed member never gets the plan of the organization. Then the granting seam
 * (`grantedEntitlements`) decides; with no grant the plan is `free`.
 */
export async function getEntitlements(event: H3Event): Promise<Entitlements> {
  const auth = await requireSession(event);
  const tenantId = auth.session.activeOrganizationId
    ? (await requireTenant(event, auth)).tenantId
    : null;
  const granted = await grantedEntitlements(event, tenantId);
  if (granted === null) return freePlan();
  const known = new Set(activeFeatures().map((feature) => feature.name));
  const limitNames: readonly string[] = LIMIT_NAMES;
  return {
    plan: granted.plan,
    features: granted.features.filter((name) => known.has(name)),
    limits: Object.fromEntries(
      Object.entries(granted.limits).filter(([name]) =>
        limitNames.includes(name),
      ),
    ),
  };
}

/** True when the paid feature is on. */
export function hasFeature(ent: Entitlements, name: string): boolean {
  return ent.features.includes(name);
}

/** The value of a limit, or null when it has no limit. */
function limitOf(ent: Entitlements, name: string): number | null {
  return ent.limits[name] ?? null;
}

/**
 * Throws 409 `limit_reached` when one more would pass the limit: `current` is the count that exists
 * now. A limit below the current use only stops new items; nothing existing is touched. Use it for
 * limits on a count of things the organization keeps (members, projects). A rate or volume limit
 * (ingest, export) keeps its own answer, 429 with `Retry-After`: it clears with time, a count does not.
 */
export function checkLimit(
  ent: Entitlements,
  name: string,
  current: number,
): void {
  const max = limitOf(ent, name);
  if (max !== null && current >= max) {
    throw createError({
      statusCode: 409,
      statusMessage: "Limit reached",
      data: { code: "limit_reached", limit: name, max },
    });
  }
}
