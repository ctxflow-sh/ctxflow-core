/** A paid feature: a stable name and the label the UI shows. */
export interface FeatureDef {
  name: string;
  label: string;
}

/**
 * Paid features this version ships. A feature is added here by the change that delivers it, never
 * before. Names only: which plan has a feature comes from the signed cert only; the plans config never grants a feature.
 */
export const FEATURES: readonly FeatureDef[] = [];

/**
 * Names of the limits. Values come from the cert of the license (instance or org); the optional plans
 * config sets them for the unlicensed `free` plan only. A name that has no value has no limit.
 */
export const LIMIT_NAMES = [
  "spans_per_month",
  "spans_hard_cap_factor",
  "retention_days",
  "max_members",
  "max_projects",
  "api_rate_limit",
] as const;

/** Surfaces that are free in every plan and can never be gated. */
const ALWAYS_FREE = [
  "ingest",
  "data_storage",
  "gdpr_deletion",
  "two_factor",
  "email_alerts",
] as const;
type AlwaysFreeName = (typeof ALWAYS_FREE)[number];

/** A feature name that may be gated: the type rejects an always-free literal at compile time. */
export type Gateable<N extends string> = N extends AlwaysFreeName ? never : N;

/** True for a surface that must never be gated. */
export function isAlwaysFree(name: string): boolean {
  return (ALWAYS_FREE as readonly string[]).includes(name);
}

/** The cert behind the entitlements of an organization: whose it is, its plan and its dates. */
export interface EntitlementLicense {
  /** `instance` when the instance cert covers every org, `org` for the cert of this org. */
  scope: "instance" | "org";
  /** Plan name as written in the cert. */
  plan: string;
  /** `active`, `grace` or `expired` (an expired cert gives no features: the plan above is `free`). */
  state: "active" | "grace" | "expired";
  /** Epoch seconds: end of the lease (instance cert) or of the paid period (org cert). */
  exp: number;
  /** Epoch seconds: end of the subscription. */
  subEnd: number;
}

/** Body of `GET /api/entitlements`. A limit that is absent has no limit. */
export interface EntitlementsResponse {
  /** Name of the plan (a label, never a price). */
  plan: string;
  features: FeatureDef[];
  limits: Record<string, number>;
  /** The cert the plan comes from (or the last org cert, when it expired); null when there is none. */
  license: EntitlementLicense | null;
}
