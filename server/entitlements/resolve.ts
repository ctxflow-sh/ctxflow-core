import type { H3Event } from "h3";
import { grantedEntitlementsSchema } from "#shared/entitlements";
import type { LimitName } from "#shared/limits";
import { log } from "../log";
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

/** Set after the first invalid grant, so it is logged once. */
let grantWarned = false;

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
  const raw = await grantedEntitlements(event, tenantId);
  if (raw === null) return freePlan();
  const parsed = grantedEntitlementsSchema.safeParse(raw);
  if (!parsed.success) {
    // Fail closed: an invalid grant gives the free plan.
    if (!grantWarned) {
      grantWarned = true;
      log.error("entitlements: invalid grant", {
        issues: parsed.error.issues.length,
      });
    }
    return freePlan();
  }
  const granted = parsed.data;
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
function limitOf(ent: Entitlements, name: LimitName): number | null {
  return ent.limits[name] ?? null;
}

/**
 * Throws 409 `limit_reached` when one more would pass the limit; `current` is the count that exists
 * now. Meant for count limits (things the organization keeps). A limit below the current use only
 * stops new items. Refusals: a feature that is off is 403 `feature_not_licensed`
 * (`requireFeature`); a rate or volume limit (ingest, export) is 429 with `Retry-After`.
 */
export function checkLimit(
  ent: Entitlements,
  name: LimitName,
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
