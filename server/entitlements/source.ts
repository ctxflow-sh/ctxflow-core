import { eq } from "drizzle-orm";
import type {
  EntitlementLicense,
  GrantedEntitlements,
} from "#shared/entitlements";
import type { CertPayload } from "#shared/license";
import { orgLicense } from "../db/schema";
import { getLicenseCert } from "../license/cache";
import { activeKeyring } from "../license/keyring";
import { nowSeconds } from "../license/service";
import { licenseState } from "../license/state";
import { verifyCert } from "../license/verify";
import { envSeconds } from "../utils/env";
import { withTenant, dbOf } from "../utils/tenant";

/** The cert facts the UI shows, with the state at `now`; null for an `unlicensed` state. */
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

/** True while a cert still gives its features: `active`, or `grace` after `exp`. */
function isLive(
  payload: CertPayload,
  now: number,
  maxSeenNow: number,
): boolean {
  const { state } = licenseState(payload, now, maxSeenNow);
  return state === "active" || state === "grace";
}

/** What a live cert grants: its plan, features and limits. */
function fromCert(
  payload: CertPayload,
  now: number,
  maxSeenNow: number,
): GrantedEntitlements {
  return {
    plan: payload.plan,
    features: payload.features,
    limits: payload.limits,
    license: licenseInfo(payload, now, maxSeenNow),
  };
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

/** The verified org cert of an org (null for none), read from the database at most every `CTXFLOW_ENTITLEMENTS_CACHE_SECONDS` (60). */
async function orgCertOf(
  orgId: string,
  instanceId: string,
): Promise<CertPayload | null> {
  const ttlMs = envSeconds("CTXFLOW_ENTITLEMENTS_CACHE_SECONDS", 60) * 1000;
  const hit = certByOrg.get(orgId);
  if (
    hit !== undefined &&
    hit.instanceId === instanceId &&
    Date.now() - hit.at < ttlMs
  ) {
    return hit.payload;
  }
  const [row] = await withTenant({ tenantId: orgId }, (uow) => {
    const tx = dbOf(uow);
    return tx
      .select({ certRaw: orgLicense.certRaw })
      .from(orgLicense)
      .where(eq(orgLicense.orgId, orgId));
  });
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
 * The one seam for grants from outside the instance configuration. A live (`active` or `grace`)
 * instance cert gives its features and limits to every org; else a live cert of this org; else
 * null (plan `free`). An expired org cert gives nothing but is still reported in `license`. The
 * caller has already checked the membership of `tenantId` (or is trusted server code). Beyond
 * that, the instance cert path reads nothing per call (per-node caches). The limits of a grant
 * are the cert's own; `resolve.ts` combines them with the configured ones.
 */
export async function grantedEntitlements(
  tenantId: string | null,
): Promise<GrantedEntitlements | null> {
  const { status, payload, maxSeenNow } = await getLicenseCert();
  const now = nowSeconds();
  if (payload !== null && isLive(payload, now, maxSeenNow)) {
    return fromCert(payload, now, maxSeenNow);
  }
  // No instance row: nothing was ever licensed here, so no org cert can be stored.
  if (tenantId === null || status.instanceId === "") return null;
  const orgCert = await orgCertOf(tenantId, status.instanceId);
  if (orgCert === null) return null;
  if (isLive(orgCert, now, maxSeenNow))
    return fromCert(orgCert, now, maxSeenNow);
  const license = licenseInfo(orgCert, now, maxSeenNow);
  // Expired: the free plan, with the expired cert still reported.
  return license === null
    ? null
    : { plan: "free", features: [], limits: {}, license };
}
