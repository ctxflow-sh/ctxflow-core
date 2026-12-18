import { z } from "zod";

/** Prefix of the signed bytes: `CERT_SIGNING_PREFIX || JCS(payload)` (RFC 8785). */
export const CERT_SIGNING_PREFIX = "ctxflow-license-v1\n";

/** Seconds a cert keeps its paid features after `exp` (the grace period): 14 days. */
export const GRACE_SECONDS = 14 * 24 * 60 * 60;

/**
 * Value of one limit in a license cert or a grant: a positive integer, or null for "no limit"
 * (which overrides a value set in the configuration). A name that is absent defers to the configuration.
 */
export const limitValueSchema = z.number().int().positive().nullable();

/** Fields the instance sends to the license server on every call. */
const instanceCallFields = {
  instance_id: z.string().min(1),
  domain: z.string().min(1),
  version: z.string().min(1),
};

/** Body of `POST /v1/activate`: a license key or the token of an activation link. */
export const activateRequestSchema = z.union([
  z.object({ key: z.string().min(1), ...instanceCallFields }),
  z.object({ activation_token: z.string().min(1), ...instanceCallFields }),
]);

/** Body of `POST /v1/renew`. */
export const renewRequestSchema = z.object({
  renewal_token: z.string().min(1),
  ...instanceCallFields,
});
