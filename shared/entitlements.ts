import { z } from "zod";
import { limitValueSchema } from "./license";

/** A paid feature: a stable name and the label the UI shows. */
const featureDefSchema = z.object({
  name: z.string(),
  label: z.string(),
});

export type FeatureDef = z.infer<typeof featureDefSchema>;

/** Surfaces that are free in every plan and can never be gated. */
const ALWAYS_FREE = [
  "ingest",
  "data_storage",
  "gdpr_deletion",
  "gdpr_export",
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

/**
 * Checks a feature list: the type rejects an always-free literal name, and this throws at runtime
 * for any other string that is always free.
 */
function defineFeatures<const T extends readonly FeatureDef[]>(
  features: T & {
    [K in keyof T]: { name: Gateable<T[K]["name"]>; label: string };
  },
): readonly FeatureDef[] {
  for (const feature of features) {
    if (isAlwaysFree(feature.name)) {
      throw new Error(`"${feature.name}" is always free and cannot be gated`);
    }
  }
  return features;
}

/**
 * Paid features this build ships. A feature is added here by the change that delivers it, never
 * before. Names only: the `free` plan never grants one.
 */
export const FEATURES = defineFeatures([]);

/** The cert behind the entitlements of an organization: whose it is, its plan and its dates. */
const entitlementLicenseSchema = z.object({
  /** `instance` when the instance cert covers every org, `org` for the cert of this org. */
  scope: z.enum(["instance", "org"]),
  /** Plan name as written in the cert. */
  plan: z.string(),
  /** `active`, `grace` or `expired` (an expired cert gives no features: the plan is `free`). */
  state: z.enum(["active", "grace", "expired"]),
  /** Epoch seconds: end of the lease (instance cert) or of the paid period (org cert). */
  exp: z.number(),
  /** Epoch seconds: end of the subscription. */
  subEnd: z.number(),
});

export type EntitlementLicense = z.infer<typeof entitlementLicenseSchema>;

/** What the grant seam returns; limits with a name that is not a `LimitName` are dropped later. A `free` grant has no limits. */
export const grantedEntitlementsSchema = z.object({
  plan: z.string().min(1),
  features: z.array(z.string()),
  /** Limits the license sets: a value, or null for no limit; a name that is absent uses the configured value. */
  limits: z.record(z.string(), limitValueSchema),
  /** The cert the grant comes from (or the expired org cert behind a `free` grant); absent for none. */
  license: entitlementLicenseSchema.nullish(),
});

export type GrantedEntitlements = z.infer<typeof grantedEntitlementsSchema>;

/** Body of `GET /api/entitlements`. A limit that is absent has no limit. */
export const entitlementsResponseSchema = z.object({
  /** Name of the plan. */
  plan: z.string(),
  /** The paid features that are on, with their labels. */
  features: z.array(featureDefSchema),
  /** Named limits (`LimitName` of `shared/limits.ts`) that have a value; one that is absent has no limit. */
  limits: z.record(z.string(), z.number()),
  /** The cert the plan comes from (or the last org cert, when it expired); null when there is none. */
  license: entitlementLicenseSchema.nullable(),
  /**
   * Whether a license source is configured (a license key or server URL in the environment, or a
   * cert of the instance or of this organization). The UI shows the license page and the plan only then.
   */
  licenseSource: z.boolean(),
});

export type EntitlementsResponse = z.infer<typeof entitlementsResponseSchema>;

/** `data` of a refused request: 403 `feature_not_licensed` or 409 `limit_reached`. */
export const gateErrorSchema = z.discriminatedUnion("code", [
  z.object({ code: z.literal("feature_not_licensed"), feature: z.string() }),
  z.object({
    code: z.literal("limit_reached"),
    limit: z.string(),
    max: z.number(),
  }),
]);

type GateError = z.infer<typeof gateErrorSchema>;

const fetchErrorSchema = z.object({
  data: z.object({ data: gateErrorSchema }),
});

/** The refusal behind a failed `$fetch`, or null. @public */
export function gateReason(error: unknown): GateError | null {
  const parsed = fetchErrorSchema.safeParse(error);
  return parsed.success ? parsed.data.data.data : null;
}
