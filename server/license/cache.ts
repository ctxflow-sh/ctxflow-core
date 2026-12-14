import { useDb } from "../utils/db";
import { envSeconds } from "../utils/env";
import type { CertPayload, LicenseStatus } from "#shared/license";
import { activeKeyring } from "./keyring";
import { syncLicenseInBackground } from "./lifecycle";
import {
  licenseEnvConfigured,
  nowSeconds,
  readSnapshot,
  statusOf,
} from "./service";
import type { LicenseSnapshot } from "./service";
import { verifyCert } from "./verify";

/** A cert as stored, and the payload it verified to (null when it did not): the signature is checked once per cert. */
interface Verified {
  raw: string | null;
  instanceId: string;
  payload: CertPayload | null;
}

interface Cached {
  at: number;
  snapshot: LicenseSnapshot;
  payload: CertPayload | null;
}

let verified: Verified | undefined;
let cached: Cached | undefined;

/** Forgets the cached status of this node, so the next read goes to the database (after a local write). */
export function dropLicenseCache(): void {
  cached = undefined;
}

/** The payload of the stored cert, verifying the signature only when the cert or the instance changed. */
async function payloadOf(
  snapshot: LicenseSnapshot,
): Promise<CertPayload | null> {
  const raw = snapshot.license?.certRaw ?? null;
  const instanceId = snapshot.instance.id;
  if (verified?.raw === raw && verified.instanceId === instanceId) {
    return verified.payload;
  }
  const result =
    raw === null
      ? null
      : await verifyCert(raw, await activeKeyring(), {
          instanceId,
          scope: "instance",
        });
  const payload = result?.ok ? result.payload : null;
  verified = { raw, instanceId, payload };
  return payload;
}

/**
 * License status and verified cert payload for the hot path (`requireFeature`): kept in memory per
 * node and re-read from the database at most every `CTXFLOW_LICENSE_CACHE_SECONDS` (60). The signature is
 * verified again only when the stored cert changes; the state is recomputed from `exp` and the
 * clock on every call, so it moves to `grace` and `expired` without a read. The payload is null
 * without a valid cert. Each read from the database may start the renewal of the cert in the
 * background (`syncLicenseInBackground`); there is no scheduled renewal.
 */
export async function getLicenseCert(): Promise<{
  status: LicenseStatus;
  payload: CertPayload | null;
  /** Highest clock reading this instance saw (epoch seconds): the state of an org cert uses it too. */
  maxSeenNow: number;
}> {
  const ttlMs = envSeconds("CTXFLOW_LICENSE_CACHE_SECONDS", 60) * 1000;
  if (cached === undefined || Date.now() - cached.at >= ttlMs) {
    const snapshot = await readSnapshot(useDb());
    const payload = await payloadOf(snapshot);
    cached = { at: Date.now(), snapshot, payload };
    syncLicenseInBackground(snapshot, payload);
  }
  return {
    status: statusOf(cached.snapshot, cached.payload, nowSeconds()),
    payload: cached.payload,
    maxSeenNow: cached.snapshot.instance.maxSeenNow,
  };
}

/** The license status alone (see `getLicenseCert`). */
export async function getLicenseStatus(): Promise<LicenseStatus> {
  return (await getLicenseCert()).status;
}

/** True when a license key or server URL is set, the instance holds a cert, or the org does (`orgHasCert`). */
export async function licenseSourceConfigured(
  orgHasCert: boolean,
): Promise<boolean> {
  if (orgHasCert || licenseEnvConfigured()) return true;
  return (await getLicenseStatus()).state !== "unlicensed";
}
