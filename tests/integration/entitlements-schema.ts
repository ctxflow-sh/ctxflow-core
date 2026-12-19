/** Wire shapes of `GET /api/v1/entitlements` and of a refused request (403 or 409), for tests that parse a response body. */
import { z } from "zod";

/** A paid feature: a stable name and the label the UI shows. */
const featureDefSchema = z.object({
  name: z.string(),
  label: z.string(),
});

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

/** `data` of a refused request: 403 `feature_not_licensed` or 409 `limit_reached`. */
export const gateErrorSchema = z.discriminatedUnion("code", [
  z.object({ code: z.literal("feature_not_licensed"), feature: z.string() }),
  z.object({
    code: z.literal("limit_reached"),
    limit: z.string(),
    max: z.number(),
  }),
]);
