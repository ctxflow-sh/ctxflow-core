import { z } from "zod";

/** Version of the cert payload this core understands. */
export const CERT_VERSION = 1;

/** Prefix of the signed bytes: `CERT_SIGNING_PREFIX || JCS(payload)` (RFC 8785). */
export const CERT_SIGNING_PREFIX = "ctxflow-license-v1\n";

/** Most signatures an envelope may carry. */
export const MAX_CERT_SIGNATURES = 8;

/** Seconds a cert keeps its paid features after `exp` (the grace period): 14 days. */
export const GRACE_SECONDS = 14 * 24 * 60 * 60;

/** Seconds before `sub_end` at which the subscription-end warning shows: 30 days. */
export const SUB_END_WARNING_SECONDS = 30 * 24 * 60 * 60;

/** Seconds between renewals of the cert (the lease lasts 30 days): 7 days. */
export const RENEW_INTERVAL_SECONDS = 7 * 24 * 60 * 60;

/** Seconds to wait after a failed call to the license server before the next sync tries again: 1 hour. */
export const RENEW_RETRY_SECONDS = 60 * 60;

/** Clock skew (seconds) against the license server above which the instance warns: 5 minutes. */
export const CLOCK_SKEW_WARNING_SECONDS = 5 * 60;

/** What a cert covers: the whole instance (self-hosted), or one organization (org-scoped certificate). */
export const LICENSE_SCOPES = ["instance", "org"] as const;
export type LicenseScope = (typeof LICENSE_SCOPES)[number];

/** Non-negative safe integer (never a float): epoch seconds. */
const epochSeconds = z.number().int().nonnegative();

/**
 * Value of one limit in a license cert or a grant: a positive integer, or null for "no limit"
 * (which overrides a value set in the configuration). A name that is absent defers to the configuration.
 */
export const limitValueSchema = z.number().int().positive().nullable();

/** One signature of the envelope; `kid` is 16 hex of the SHA-256 of the raw public key. */
export const certSignatureSchema = z.object({
  alg: z.string().min(1).max(32),
  kid: z.string().min(1).max(64),
  /** base64url. */
  sig: z.string().min(1).max(8192),
});
export type CertSignature = z.infer<typeof certSignatureSchema>;

/**
 * Envelope of a cert. The payload stays raw here: it is validated by `certPayloadSchema` only
 * after its signature verified, and the signed bytes come from the raw JSON, never from zod's output.
 */
export const certEnvelopeSchema = z.object({
  payload: z.record(z.string(), z.unknown()),
  signatures: z.array(certSignatureSchema).min(1),
});
export type CertEnvelope = z.infer<typeof certEnvelopeSchema>;

/** Fields every cert payload has, whatever its scope. */
const certBase = z.object({
  v: z.literal(CERT_VERSION),
  license_id: z.string().min(1),
  /** The instance the cert is bound to. */
  instance_id: z.string().min(1),
  plan: z.string().min(1),
  /** Names of paid features; names the running version does not know are ignored. */
  features: z.array(z.string()),
  /** Limit values by name: a positive integer, or null for no limit; a name that is absent uses the configured value. */
  limits: z.record(z.string(), limitValueSchema),
  iat: epochSeconds,
  /** End of the lease (instance cert) or of the paid period (org cert). */
  exp: epochSeconds,
  /** End of the subscription. */
  sub_end: epochSeconds,
});

/** Signed payload of a cert (version 1). Unknown fields are ignored. */
export const certPayloadSchema = z.discriminatedUnion("scope", [
  certBase.extend({ scope: z.literal("instance") }),
  certBase.extend({ scope: z.literal("org"), org_id: z.string().min(1) }),
]);
export type CertPayload = z.infer<typeof certPayloadSchema>;

/** Why a cert was not accepted. Stable codes: clients may switch on them. */
export const CERT_REJECTIONS = [
  "malformed",
  "too_many_signatures",
  "duplicate_signature",
  "payload_values",
  "bad_signature",
  "missing_signature",
  "unknown_version",
  "invalid_payload",
  "iat_after_exp",
  "wrong_instance",
  "wrong_scope",
  "wrong_org",
] as const;
export type CertRejection = (typeof CERT_REJECTIONS)[number];

/** State of the license (computed from `exp`, `sub_end` and the clock; never stored). */
export const LICENSE_STATES = [
  "unlicensed",
  "active",
  "grace",
  "expired",
] as const;
export type LicenseState = (typeof LICENSE_STATES)[number];

/** Body of `GET /api/license`. Without a valid cert only `state` and `instanceId` are meaningful. */
export const licenseStatusSchema = z.object({
  state: z.enum(LICENSE_STATES),
  instanceId: z.string(),
  plan: z.string().nullable(),
  features: z.array(z.string()),
  exp: epochSeconds.nullable(),
  subEnd: epochSeconds.nullable(),
  /** True when the license is `active` and `sub_end` is less than 30 days away. */
  subEndWarning: z.boolean(),
  /** Epoch seconds of the last activation or renewal; null for a pasted cert. */
  lastRenewedAt: epochSeconds.nullable(),
  /** License server time minus the local clock at the last grant, in seconds; null before any grant. */
  clockSkewSeconds: z.number().int().nullable(),
  /** True when the skew is above 5 minutes. */
  clockSkewWarning: z.boolean(),
  /** True when `CTXFLOW_LICENSE_KEY` is set: the key comes from the environment (the value is never sent). */
  keyFromEnv: z.boolean(),
});
export type LicenseStatus = z.infer<typeof licenseStatusSchema>;

/** What every signed-in user sees: the status without the instance id, the clock skew value, the key source and the last renewal. */
export const licenseStatusReducedSchema = licenseStatusSchema.omit({
  instanceId: true,
  clockSkewSeconds: true,
  keyFromEnv: true,
  lastRenewedAt: true,
});
export type LicenseStatusReduced = z.infer<typeof licenseStatusReducedSchema>;

/**
 * Body of `GET /api/license`: the full status for an instance admin (`canManage` true, see
 * `CTXFLOW_INSTANCE_ADMINS`), the reduced one for everyone else.
 */
export const licenseStatusResponseSchema = z.discriminatedUnion("canManage", [
  licenseStatusSchema.extend({ canManage: z.literal(true) }),
  licenseStatusReducedSchema.extend({ canManage: z.literal(false) }),
]);
export type LicenseStatusResponse = z.infer<typeof licenseStatusResponseSchema>;
/** The full shape, as an instance admin gets it. */
export type LicenseStatusAdmin = Extract<
  LicenseStatusResponse,
  { canManage: true }
>;

/** Body of `POST /api/license/cert`: the cert as pasted (raw JSON text). */
export const pasteCertBodySchema = z.object({
  cert: z.string().trim().min(1).max(65536),
});
export type PasteCertBody = z.infer<typeof pasteCertBodySchema>;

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
export type ActivateRequest = z.infer<typeof activateRequestSchema>;

/** Body of `POST /v1/renew`. */
export const renewRequestSchema = z.object({
  renewal_token: z.string().min(1),
  ...instanceCallFields,
});
export type RenewRequest = z.infer<typeof renewRequestSchema>;

/** Response of `activate` and `renew`: the cert (raw JSON text) and the next renewal token. */
export const licenseGrantSchema = z.object({
  cert: z.string().min(1),
  renewal_token: z.string().min(1),
  /** Epoch seconds at the server, to flag a skewed clock. */
  server_time: epochSeconds.optional(),
});
export type LicenseGrant = z.infer<typeof licenseGrantSchema>;

/**
 * Body of `POST /api/license/activate`: the key typed in the form, or the token of the email link.
 * `replace: true` is the explicit confirmation that the activation may replace the license the
 * instance already holds; without it such an activation is refused (`replace_required`).
 */
export const activateBodySchema = z.union([
  z.object({
    key: z.string().trim().min(1).max(512),
    replace: z.boolean().optional(),
  }),
  z.object({
    activation_token: z.string().trim().min(1).max(2048),
    replace: z.boolean().optional(),
  }),
]);
export type ActivateBody = z.infer<typeof activateBodySchema>;

/** Why a call to the license server (or the attempt to make it) did not give a license. Stable codes. */
export const LICENSE_CALL_FAILURES = [
  /** 401: key, activation token or renewal token not valid. */
  "invalid_credential",
  /** 409: every instance of the license is taken. */
  "max_instances",
  /** 410: the license was cancelled; the stored cert is kept. */
  "license_cancelled",
  /** No answer, a timeout or a server error. */
  "unreachable",
  /** The answer did not match the contract, or its cert did not verify. */
  "bad_grant",
  /** The grant is older than the stored cert of the license. */
  "older_cert",
  /** Another node holds the lease on the license server calls. */
  "busy",
  /** The lease expired before the cert was written. */
  "lease_lost",
  /** Nothing to renew: the instance has no renewal token. */
  "not_activated",
  /** 404: the license server has no license for this organization. */
  "not_found",
  /** The instance already holds a license and the request did not confirm the replacement. */
  "replace_required",
] as const;
export type LicenseCallFailure = (typeof LICENSE_CALL_FAILURES)[number];

/** Body of `POST /api/license/org-cert` (pushed by the license server) and answer of `GET /v1/org-cert`: the org cert as raw JSON text. */
export const orgCertBodySchema = z.object({
  cert: z.string().trim().min(1).max(65536),
});
export type OrgCertBody = z.infer<typeof orgCertBodySchema>;

/** Every `data.reason` a license failure carries: a failed call to the license server, or a refused cert. */
export const licenseReasonSchema = z.enum([
  ...LICENSE_CALL_FAILURES,
  ...CERT_REJECTIONS,
  "unknown_org",
  "not_initialized",
]);
export type LicenseFailureReason = z.infer<typeof licenseReasonSchema>;
