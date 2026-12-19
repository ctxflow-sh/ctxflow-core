/** Prefix of the signed bytes: `CERT_SIGNING_PREFIX || JCS(payload)` (RFC 8785). */
export const CERT_SIGNING_PREFIX = "ctxflow-license-v1\n";

/** Seconds a cert keeps its paid features after `exp` (the grace period): 14 days. */
export const GRACE_SECONDS = 14 * 24 * 60 * 60;
