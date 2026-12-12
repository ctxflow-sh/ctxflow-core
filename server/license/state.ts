import {
  GRACE_SECONDS,
  SUB_END_WARNING_SECONDS,
  type CertPayload,
  type LicenseState,
} from "#shared/license";

/**
 * State of a license from the cert times and the clock, all in epoch seconds. `maxSeenNow` is the
 * highest time this instance ever saw: the state uses `max(now, maxSeenNow)`, so setting the clock
 * back never lengthens a license. No cert means `unlicensed`. `subEndWarning` is true while the
 * license is `active` and `sub_end` is less than 30 days away.
 */
export function licenseState(
  cert: Pick<CertPayload, "exp" | "sub_end"> | null,
  now: number,
  maxSeenNow: number,
): { state: LicenseState; subEndWarning: boolean } {
  if (cert === null) return { state: "unlicensed", subEndWarning: false };
  const effective = Math.max(now, maxSeenNow);
  if (effective < cert.exp) {
    return {
      state: "active",
      subEndWarning: cert.sub_end - effective < SUB_END_WARNING_SECONDS,
    };
  }
  const state = effective < cert.exp + GRACE_SECONDS ? "grace" : "expired";
  return { state, subEndWarning: false };
}
