import { createError } from "h3";
import type { H3Event } from "h3";
import {
  grantedEntitlementsSchema,
  type EntitlementLicense,
  type GrantedEntitlements,
} from "#shared/entitlements";
import type { LimitName } from "#shared/limits";
import { log } from "../log";
import { LIMIT_NAMES, getLimit } from "../limits/get-limit";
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
  /** The cert the plan comes from, or the expired org cert; null for none. */
  license: EntitlementLicense | null;
}

/** The `free` plan: no paid features, and the named limits of the configuration. */
function freePlan(): Entitlements {
  return {
    plan: "free",
    features: [],
    limits: effectiveLimitsOf(null),
    license: null,
  };
}

/** Set after the first invalid grant, so it is logged once. */
let grantWarned = false;

/**
 * The valid grant of an organization (null: no license, or an invalid grant, which is the free
 * plan). An invalid grant is logged once, with the paths of its issues and never their values.
 */
async function grantOf(
  tenantId: string | null,
): Promise<GrantedEntitlements | null> {
  const raw = await grantedEntitlements(tenantId);
  if (raw === null) return null;
  const parsed = grantedEntitlementsSchema.safeParse(raw);
  if (parsed.success) return parsed.data;
  if (!grantWarned) {
    grantWarned = true;
    log.error("entitlements: invalid grant", {
      issues: parsed.error.issues.length,
      paths: parsed.error.issues.map((issue) => issue.path.join(".")).join(","),
    });
  }
  return null;
}

/**
 * Effective value of a limit: the grant's when its `limits` has the name (null: no limit, even if
 * the configuration sets one), else the configured value. `onInvalid` is that of `getLimit`.
 */
function limitFrom(
  grant: GrantedEntitlements | null,
  name: LimitName,
  options: { onInvalid?: "throw" | "unset" },
): number | null {
  if (grant !== null && Object.hasOwn(grant.limits, name)) {
    return grant.limits[name] ?? null;
  }
  return getLimit(name, options);
}

/** The effective limits of a grant: every named limit that has a value (an invalid configured value reads as unset). */
function effectiveLimitsOf(
  grant: GrantedEntitlements | null,
): Record<string, number> {
  const limits: Record<string, number> = {};
  for (const name of LIMIT_NAMES) {
    const value = limitFrom(grant, name, { onInvalid: "unset" });
    if (value !== null) limits[name] = value;
  }
  return limits;
}

/** What a grant gives: its plan, the features this build knows, the effective limits. */
function entitlementsOf(grant: GrantedEntitlements | null): Entitlements {
  if (grant === null) return freePlan();
  const known = new Set(activeFeatures().map((feature) => feature.name));
  return {
    plan: grant.plan,
    license: grant.license ?? null,
    features: grant.features.filter((name) => known.has(name)),
    limits: effectiveLimitsOf(grant),
  };
}

/**
 * Entitlements of a request. The session is read first (401); a session with an active
 * organization is always membership-checked (`requireTenant`: 409 or 403), on every path, so a
 * removed member never gets the plan of the organization. Then the granting seam
 * (`grantedEntitlements`) decides; with no grant the plan is `free`. Limits are the license's
 * value for a name it sets, else the configured one.
 */
export async function getEntitlements(event: H3Event): Promise<Entitlements> {
  const auth = await requireSession(event);
  const tenantId = auth.session.activeOrganizationId
    ? (await requireTenant(event, auth)).tenantId
    : null;
  return entitlementsOf(await grantOf(tenantId));
}

/** Entitlements of an organization for trusted server code without a session (ingest); no membership check. */
export async function orgEntitlements(orgId: string): Promise<Entitlements> {
  return entitlementsOf(await grantOf(orgId));
}

/** Effective value of one limit of an organization, or null; trusted server code only (see `orgEntitlements`). */
export async function getOrgLimit(
  orgId: string,
  name: LimitName,
  options: { onInvalid?: "throw" | "unset" } = {},
): Promise<number | null> {
  return limitFrom(await grantOf(orgId), name, options);
}

/** True when the paid feature is on. */
export function hasFeature(ent: Entitlements, name: string): boolean {
  return ent.features.includes(name);
}

/** The value of a limit, or null when it has no limit. */
function limitOf(ent: Entitlements, name: LimitName): number | null {
  return ent.limits[name] ?? null;
}

/** The 409 `limit_reached` refusal of a limit (the body `gateErrorSchema` describes). */
function limitReached(name: LimitName, max: number): never {
  throw createError({
    statusCode: 409,
    statusMessage: "Limit reached",
    data: { code: "limit_reached", limit: name, max },
  });
}

/**
 * 409 `limit_reached` when one more would pass a count limit; `current` is the count that exists.
 * A limit below the current use only stops new items. Rate limits (ingest, export) are 429.
 */
export function checkLimit(
  ent: Entitlements,
  name: LimitName,
  current: number,
): void {
  const max = limitOf(ent, name);
  if (max !== null && current >= max) limitReached(name, max);
}

/**
 * A default for a setting with a ceiling: `value` capped at the limit, and the limit itself when
 * `value` is null ("no end"). Without a limit, `value` as it is.
 */
export function capToLimit(
  ent: Entitlements,
  name: LimitName,
  value: number,
): number;
export function capToLimit(
  ent: Entitlements,
  name: LimitName,
  value: number | null,
): number | null;
export function capToLimit(
  ent: Entitlements,
  name: LimitName,
  value: number | null,
): number | null {
  const max = limitOf(ent, name);
  if (max === null) return value;
  return value === null ? max : Math.min(value, max);
}

/** 409 `limit_reached` when `value` is above the limit (equal passes); `Infinity` is "no end". */
export function checkCeiling(
  ent: Entitlements,
  name: LimitName,
  value: number,
): void {
  const max = limitOf(ent, name);
  if (max !== null && value > max) limitReached(name, max);
}
