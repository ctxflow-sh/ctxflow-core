import { eq } from "drizzle-orm";
import type { H3Event } from "h3";
import { z } from "zod";
import { LIMIT_NAMES } from "#shared/entitlements";
import type { LicenseMode } from "#shared/license";
import { orgSubscription } from "../db/schema";
import { getLicenseCert } from "../license/cache";
import { log } from "../log";
import { withTenant } from "../utils/tenant";
import { activeFeatures } from "./catalog";
import { getPlansConfig } from "./plans-config";

/** What an organization (or the whole instance, self-hosted) may use. */
export interface Entitlements {
  mode: LicenseMode;
  plan: string;
  /** Names of the paid features that are on; only names this build knows. */
  features: readonly string[];
  /** Limit values by name; a name that is absent has no limit. */
  limits: Readonly<Record<string, number>>;
}

/** No cert, or one that is expired: no paid features, no limits. */
const COMMUNITY: Entitlements = {
  mode: "self_hosted",
  plan: "community",
  features: [],
  limits: {},
};

/** Keeps the feature names this build knows; names from a newer cert or config are ignored. */
function knownFeatures(names: readonly string[]): string[] {
  const known = new Set(activeFeatures().map((feature) => feature.name));
  return names.filter((name) => known.has(name));
}

/** Keeps the limit names of the catalog. */
function knownLimits(limits: Readonly<Record<string, number>>) {
  const known: readonly string[] = LIMIT_NAMES;
  return Object.fromEntries(
    Object.entries(limits).filter(([name]) => known.includes(name)),
  );
}

/** The Free plan of Cloud, from the private plans config. */
function freePlan(): Entitlements {
  const { free } = getPlansConfig();
  return {
    mode: "cloud",
    plan: "free",
    features: knownFeatures(free.features),
    limits: knownLimits(free.limits),
  };
}

const snapshotSchema = z.object({
  plan: z.string().min(1),
  features: z.array(z.string()),
  limits: z.record(z.string(), z.number().int().nonnegative()),
});

interface CachedOrg {
  at: number;
  entitlements: Entitlements;
}

/** Most orgs a node keeps: past it the map is cleared, so it cannot grow without bound. */
const MAX_CACHED_ORGS = 5000;
const byOrg = new Map<string, CachedOrg>();

/** Reads the resolved snapshot of an org; no row (or an unreadable one) is Free. */
async function readOrgPlan(orgId: string): Promise<Entitlements> {
  const [row] = await withTenant({ tenantId: orgId }, (tx) =>
    tx
      .select()
      .from(orgSubscription)
      .where(eq(orgSubscription.tenantId, orgId)),
  );
  if (!row) return freePlan();
  const parsed = snapshotSchema.safeParse(row);
  if (!parsed.success) {
    log.error("org_subscription row is unreadable: the org runs as Free", {
      orgId,
    });
    return freePlan();
  }
  return {
    mode: "cloud",
    plan: parsed.data.plan,
    features: knownFeatures(parsed.data.features),
    limits: knownLimits(parsed.data.limits),
  };
}

/** The Cloud entitlements of an org, kept per node for `entitlementsCacheSeconds`. */
async function cloudEntitlements(orgId: string | null): Promise<Entitlements> {
  if (orgId === null) return freePlan();
  const ttlMs = useRuntimeConfig().entitlementsCacheSeconds * 1000;
  const hit = byOrg.get(orgId);
  if (hit !== undefined && Date.now() - hit.at < ttlMs) return hit.entitlements;
  const entitlements = await readOrgPlan(orgId);
  if (byOrg.size >= MAX_CACHED_ORGS) byOrg.clear();
  byOrg.set(orgId, { at: Date.now(), entitlements });
  return entitlements;
}

/**
 * Entitlements of a request (its session's active organization) or of an organization id.
 * The mode comes from the verified cert, never from configuration: self-hosted gives the cert's
 * features and limits to the whole instance (only while `active` or `grace`); `org_subscription`
 * counts only under a current cloud cert. Anything else is Community. No database or network read
 * happens per call beyond the per-node caches.
 */
export async function getEntitlements(
  target: H3Event | string | null,
): Promise<Entitlements> {
  // The session is checked first, so a request without one is a 401 whatever the mode.
  const orgId =
    target === null || typeof target === "string"
      ? target
      : ((await requireSession(target)).session.activeOrganizationId ?? null);
  const { status, payload } = await getLicenseCert();
  const live = status.state === "active" || status.state === "grace";
  if (!live || payload === null) return COMMUNITY;
  if (payload.mode === "cloud") return cloudEntitlements(orgId);
  return {
    mode: "self_hosted",
    plan: payload.plan,
    features: knownFeatures(payload.features),
    limits: knownLimits(payload.limits),
  };
}

/** True when the paid feature is on. */
export function hasFeature(ent: Entitlements, name: string): boolean {
  return ent.features.includes(name);
}

/** The value of a limit, or null when it has no limit. */
export function getLimit(ent: Entitlements, name: string): number | null {
  return ent.limits[name] ?? null;
}

/**
 * Throws 409 `limit_reached` when one more would pass the limit: `current` is the count that exists
 * now. A limit below the current use only stops new items; nothing existing is touched.
 */
export function checkLimit(
  ent: Entitlements,
  name: string,
  current: number,
): void {
  const max = getLimit(ent, name);
  if (max !== null && current >= max) {
    throw createError({
      statusCode: 409,
      statusMessage: "Limit reached",
      data: { code: "limit_reached", limit: name, max },
    });
  }
}
