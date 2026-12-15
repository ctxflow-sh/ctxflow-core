import {
  CLOCK_SKEW_WARNING_SECONDS,
  RENEW_INTERVAL_SECONDS,
  RENEW_RETRY_SECONDS,
  type CertPayload,
  type LicenseFailureReason,
  type LicenseStatus,
} from "#shared/license";
import { domainError, type DomainError } from "../errors";
import { licenseState } from "./state";

/** What the rules read of the instance row. */
interface InstanceRecord {
  id: string;
  maxSeenNow: number;
  lastAttemptAt: Date | null;
  clockSkewSeconds: number | null;
}

/** What the rules read of the stored instance cert. */
interface LicenseRecord {
  certRaw: string;
  renewalToken: string | null;
  lastRenewedAt: Date | null;
}

/** What the database holds about the license: the instance row and the stored cert, if any. */
export interface LicenseSnapshot {
  instance: InstanceRecord;
  license: LicenseRecord | null;
}

/** The snapshot of an instance that never stored a license: no id yet (`""`), no clock reading, no cert. */
export const EMPTY_SNAPSHOT: LicenseSnapshot = {
  instance: {
    id: "",
    maxSeenNow: 0,
    lastAttemptAt: null,
    clockSkewSeconds: null,
  },
  license: null,
};

/** Seconds since the epoch, from the clock of this node. */
export const nowSeconds = (): number => Math.floor(Date.now() / 1000);

/** Epoch seconds of a database timestamp. */
const toSeconds = (at: Date | null): number | null =>
  at === null ? null : Math.floor(at.getTime() / 1000);

/** True when the environment names a license source: a license key or an explicit license server URL. */
export function licenseEnvConfigured(): boolean {
  return (
    (process.env.CTXFLOW_LICENSE_KEY?.trim() ?? "") !== "" ||
    (process.env.CTXFLOW_LICENSE_SERVER_URL?.trim() ?? "") !== ""
  );
}

/** The status of a snapshot whose cert was already verified (`payload`, or null for none). */
export function statusOf(
  snapshot: LicenseSnapshot,
  payload: CertPayload | null,
  now: number,
): LicenseStatus {
  const { state, subEndWarning } = licenseState(
    payload,
    now,
    snapshot.instance.maxSeenNow,
  );
  const skew = snapshot.instance.clockSkewSeconds;
  return {
    state,
    instanceId: snapshot.instance.id,
    plan: payload?.plan ?? null,
    features: payload?.features ?? [],
    exp: payload?.exp ?? null,
    subEnd: payload?.sub_end ?? null,
    subEndWarning,
    lastRenewedAt: toSeconds(snapshot.license?.lastRenewedAt ?? null),
    clockSkewSeconds: skew,
    clockSkewWarning:
      skew !== null && Math.abs(skew) > CLOCK_SKEW_WARNING_SECONDS,
    keyFromEnv: (process.env.CTXFLOW_LICENSE_KEY?.trim() ?? "") !== "",
  };
}

/** True while the background sync should leave the license server alone after a failed call. */
export function retryGateClosed(snapshot: LicenseSnapshot): boolean {
  const last = snapshot.instance.lastAttemptAt;
  return (
    last !== null && Date.now() < last.getTime() + RENEW_RETRY_SECONDS * 1000
  );
}

/** True when `last_renewed_at + 7 days <= now` (local clock). */
export function renewalDue(snapshot: LicenseSnapshot): boolean {
  const last = snapshot.license?.lastRenewedAt;
  if (last === null || last === undefined) return false;
  return Date.now() >= last.getTime() + RENEW_INTERVAL_SECONDS * 1000;
}

/** True when the stored license needs a call to the license server: a renewal is due, or the env key has no live cert. */
export function syncNeeded(
  snapshot: LicenseSnapshot,
  payload: CertPayload | null,
): boolean {
  const hasToken = (snapshot.license?.renewalToken ?? null) !== null;
  if (hasToken && renewalDue(snapshot)) return true;
  const key = process.env.CTXFLOW_LICENSE_KEY?.trim() ?? "";
  if (key === "") return false;
  const { state } = statusOf(snapshot, payload, nowSeconds());
  return !(state === "active" || state === "grace") || !hasToken;
}

function unreachable(reason: never): never {
  throw new Error(`unhandled license failure reason: ${String(reason)}`);
}

/**
 * The `DomainError` of a failed call to the license server or a refused cert: the code of each
 * reason (and so its HTTP status) as before, with the stable `data.reason` that the UI switches on.
 * `message` is the old status message ("License request failed" for a call, "Certificate rejected"
 * for a cert). A new reason fails to compile.
 */
export function licenseFailure(
  reason: LicenseFailureReason,
  message?: string,
): DomainError {
  const data = { reason };
  switch (reason) {
    case "unreachable":
    case "bad_grant":
      return domainError("LICENSE_SERVER_UNREACHABLE", message, data);
    case "license_cancelled":
      return domainError("LICENSE_CANCELLED", message, data);
    case "not_found":
      return domainError("LICENSE_NOT_FOUND", message, data);
    case "max_instances":
    case "older_cert":
    case "busy":
    case "lease_lost":
    case "not_activated":
    case "replace_required":
      return domainError("LICENSE_CONFLICT", message, data);
    case "invalid_credential":
    case "malformed":
    case "too_many_signatures":
    case "duplicate_signature":
    case "payload_values":
    case "bad_signature":
    case "missing_signature":
    case "unknown_version":
    case "invalid_payload":
    case "iat_after_exp":
    case "wrong_instance":
    case "wrong_scope":
    case "wrong_org":
    case "unknown_org":
    case "not_initialized":
      return domainError("LICENSE_REJECTED", message, data);
    default:
      return unreachable(reason);
  }
}
