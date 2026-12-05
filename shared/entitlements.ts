import type { LicenseMode } from "./license.ts";

/** A paid feature: a stable name and the label the UI shows. */
export interface FeatureDef {
  name: string;
  label: string;
}

/**
 * Paid features this version ships. A feature is added here by the change that delivers it, never
 * before. Names only: which plan has a feature comes from the cert or from the private plans config.
 */
export const FEATURES: readonly FeatureDef[] = [];

/** Names of the limits. Values come from the cert (self-hosted) or the plans config (Cloud); no key means no limit. */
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

/** Body of `GET /api/entitlements`. A limit that is absent has no limit. */
export interface EntitlementsResponse {
  mode: LicenseMode;
  /** Name of the plan (a label, never a price). */
  plan: string;
  features: FeatureDef[];
  limits: Record<string, number>;
}
