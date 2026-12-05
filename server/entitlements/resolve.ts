import { eq } from "drizzle-orm";
import type { H3Event } from "h3";
import { LIMIT_NAMES, type EntitlementLicense } from "#shared/entitlements";
import type { CertPayload } from "#shared/license";
import { orgLicense } from "../db/schema";
import { getLicenseCert } from "../license/cache";
import { activeKeyring } from "../license/keyring";
import { nowSeconds } from "../license/service";
import { licenseState } from "../license/state";
import { verifyCert } from "../license/verify";
import { requireTenant } from "../utils/require-permission";
import { withTenant } from "../utils/tenant";
import { activeFeatures } from "./catalog";
import { getPlansConfig } from "./plans-config";

/** What an organization may use. */
export interface Entitlements {
  plan: string;
  /** Names of the paid features that are on; only names this build knows. */
  features: readonly string[];
  /** Limit values by name; a name that is absent has no limit. */
  limits: Readonly<Record<string, number>>;
  /** The cert the plan comes from, or the expired org cert; null for none. */
  license: EntitlementLicense | null;
}

/** Keeps the feature names this build knows; names from a newer cert are ignored. */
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

/**
 * The unlicensed plan, in both modes: no paid features, and the limits of `CTXFLOW_PLANS_CONFIG`
 * when it is set (none otherwise). The config never grants a feature.
 */
function freePlan(license: EntitlementLicense | null = null): Entitlements {
  return {
    plan: "free",
    features: [],
    limits: knownLimits(getPlansConfig()?.free.limits ?? {}),
    license,
  };
}

/** The cert facts the UI shows, with the state at `now`. Never called for an `unlicensed` state. */
function licenseInfo(
  payload: CertPayload,
  now: number,
  maxSeenNow: number,
): EntitlementLicense | null {
  const { state } = licenseState(payload, now, maxSeenNow);
  if (state === "unlicensed") return null;
  return {
    scope: payload.scope,
    plan: payload.plan,
    state,
    exp: payload.exp,
    subEnd: payload.sub_end,
  };
}

/** What a verified cert gives. */
function fromCert(
  payload: CertPayload,
  now: number,
  maxSeenNow: number,
): Entitlements {
  return {
    plan: payload.plan,
    features: knownFeatures(payload.features),
    limits: knownLimits(payload.limits),
    license: licenseInfo(payload, now, maxSeenNow),
  };
}

/** True while a cert still gives its features: `active`, or `grace` after `exp`. */
function isLive(
  payload: CertPayload,
  now: number,
  maxSeenNow: number,
): boolean {
  const { state } = licenseState(payload, now, maxSeenNow);
  return state === "active" || state === "grace";
}

interface OrgCertEntry {
  at: number;
  /** Cert text as stored; the signature is verified again only when it changes. */
  raw: string | null;
  instanceId: string;
  payload: CertPayload | null;
}

/** Most orgs a node keeps: past it the oldest entries are evicted. */
const MAX_CACHED_ORGS = 5000;
const certByOrg = new Map<string, OrgCertEntry>();

/** Forgets the cached cert of an org on this node (after a local write). */
export function dropOrgCertCache(orgId: string): void {
  certByOrg.delete(orgId);
}

/** The verified org cert of an org (null for none), read from the database at most every `entitlementsCacheSeconds`. */
async function orgCertOf(
  orgId: string,
  instanceId: string,
): Promise<CertPayload | null> {
  const ttlMs = useRuntimeConfig().entitlementsCacheSeconds * 1000;
  const hit = certByOrg.get(orgId);
  if (
    hit !== undefined &&
    hit.instanceId === instanceId &&
    Date.now() - hit.at < ttlMs
  ) {
    return hit.payload;
  }
  const [row] = await withTenant({ tenantId: orgId }, (tx) =>
    tx
      .select({ certRaw: orgLicense.certRaw })
      .from(orgLicense)
      .where(eq(orgLicense.orgId, orgId)),
  );
  const raw = row?.certRaw ?? null;
  let payload: CertPayload | null;
  if (hit !== undefined && hit.raw === raw && hit.instanceId === instanceId) {
    payload = hit.payload;
  } else if (raw === null) {
    payload = null;
  } else {
    const verified = await verifyCert(raw, await activeKeyring(), {
      instanceId,
      scope: "org",
      orgId,
    });
    payload = verified.ok ? verified.payload : null;
  }
  certByOrg.delete(orgId);
  // Oldest first (Map insertion order): make room for this entry.
  for (const oldest of certByOrg.keys()) {
    if (certByOrg.size < MAX_CACHED_ORGS) break;
    certByOrg.delete(oldest);
  }
  certByOrg.set(orgId, { at: Date.now(), raw, instanceId, payload });
  return payload;
}

/**
 * Entitlements of a request (its session's active organization) or of an organization id.
 * The session is read first (401), so an unauthenticated request causes no license read. A session
 * with an active organization is always membership-checked (`requireTenant`: 401, 409 or 403 as
 * `requirePermission`), on every path, so a removed member never gets the plan of the org, not even
 * the instance features. Then: a valid instance cert (`active` or `grace`) gives its features to
 * every org; else a valid org cert of this org; else the `free` plan. A session without an active
 * organization gets the instance features or `free`. Beyond the session and the membership read, the
 * instance cert path does no entitlement read per call (per-node caches).
 *
 * An organization id skips the session and the membership check: only trusted server code (tasks,
 * never a value from a request) may pass one.
 */
export async function getEntitlements(
  target: H3Event | string | null,
): Promise<Entitlements> {
  const event = typeof target === "object" && target !== null ? target : null;
  const auth = event === null ? undefined : await requireSession(event);
  let orgId = typeof target === "string" ? target : null;
  if (event !== null && auth?.session.activeOrganizationId) {
    orgId = (await requireTenant(event, auth)).tenantId;
  }
  const { status, payload, maxSeenNow } = await getLicenseCert();
  const now = nowSeconds();
  if (payload !== null && isLive(payload, now, maxSeenNow)) {
    return fromCert(payload, now, maxSeenNow);
  }
  if (orgId === null) return freePlan();
  const orgCert = await orgCertOf(orgId, status.instanceId);
  if (orgCert === null) return freePlan();
  return isLive(orgCert, now, maxSeenNow)
    ? fromCert(orgCert, now, maxSeenNow)
    : freePlan(licenseInfo(orgCert, now, maxSeenNow));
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
