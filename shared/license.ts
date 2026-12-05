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

/** Seconds to wait after a failed call to the license server before the cron tries again: 1 hour. */
export const RENEW_RETRY_SECONDS = 60 * 60;

/** Clock skew (seconds) against the license server above which the instance warns: 5 minutes. */
export const CLOCK_SKEW_WARNING_SECONDS = 5 * 60;

/** Where the cert applies: the whole self-hosted instance, or our own Cloud deployment. */
export const LICENSE_MODES = ["self_hosted", "cloud"] as const;
export type LicenseMode = (typeof LICENSE_MODES)[number];

/** Non-negative safe integer (never a float): epoch seconds, limit values. */
const epochSeconds = z.number().int().nonnegative();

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

/** Signed payload of a cert (version 1). Unknown fields are ignored. */
export const certPayloadSchema = z.object({
  v: z.literal(CERT_VERSION),
  license_id: z.string().min(1),
  mode: z.enum(LICENSE_MODES),
  /** The instance the cert is bound to. */
  instance_id: z.string().min(1),
  plan: z.string().min(1),
  /** Names of paid features; names the running version does not know are ignored. */
  features: z.array(z.string()),
  /** Limit values by name; empty on self-hosted certs. */
  limits: z.record(z.string(), z.number().int().nonnegative()),
  iat: epochSeconds,
  /** End of the lease. */
  exp: epochSeconds,
  /** End of the subscription. */
  sub_end: epochSeconds,
});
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
] as const;
export type CertRejection = (typeof CERT_REJECTIONS)[number];

/** State of the license (computed from `exp`, `sub_end` and the clock; never stored). */
export const LICENSE_STATES = [
  "community",
  "active",
  "grace",
  "expired",
] as const;
export type LicenseState = (typeof LICENSE_STATES)[number];

/** Body of `GET /api/license`. Without a valid cert only `state` and `instanceId` are meaningful. */
export const licenseStatusSchema = z.object({
  state: z.enum(LICENSE_STATES),
  instanceId: z.string(),
  mode: z.enum(LICENSE_MODES).nullable(),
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
});
export type LicenseStatus = z.infer<typeof licenseStatusSchema>;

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

/** Body of `POST /api/license/activate`: the key typed in the form, or the token of the email link. */
export const activateBodySchema = z.union([
  z.object({ key: z.string().trim().min(1).max(512) }),
  z.object({ activation_token: z.string().trim().min(1).max(2048) }),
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
] as const;
export type LicenseCallFailure = (typeof LICENSE_CALL_FAILURES)[number];
