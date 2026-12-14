import { useDb } from "../utils/db";
import { eq, sql } from "drizzle-orm";
import {
  RENEW_INTERVAL_SECONDS,
  RENEW_RETRY_SECONDS,
  type CertPayload,
  type LicenseCallFailure,
  type LicenseStatus,
} from "#shared/license";
import { instance } from "../db/schema";
import { log } from "../log";
import { background } from "../utils/request-scope";
import { dropLicenseCache } from "./cache";
import { requestActivate, requestRenew, type ServerCall } from "./client";
import { withLease } from "./lease";
import {
  installCert,
  loadSnapshot,
  renewalTokenOf,
  nowSeconds,
  readLicenseStatus,
  statusOf,
  touchInstance,
  verifiedPayload,
  type LicenseSnapshot,
} from "./service";

/** Build-time constant (see `replace` in `nitro.config.ts`): the version of this build. */
declare const __CTXFLOW_VERSION__: string;

type Db = ReturnType<typeof useDb>;

/**
 * `ran` is false when nothing needed doing (the cert is fresh, or another node already did it).
 * Activation and renewal never fail with `not_found`: that is the answer for an org cert only.
 */
export type LifecycleResult =
  | { ok: true; status: LicenseStatus; ran: boolean }
  | { ok: false; reason: Exclude<LicenseCallFailure, "not_found"> };

/** What the license server needs to know about this deployment, besides the credential. */
function callFields(instanceId: string): {
  instance_id: string;
  domain: string;
  version: string;
} {
  let domain = "localhost";
  try {
    domain = new URL(process.env.BETTER_AUTH_URL ?? "").host;
  } catch {
    // No public URL configured: the placeholder stays.
  }
  return {
    instance_id: instanceId,
    domain,
    version: __CTXFLOW_VERSION__,
  };
}

/** Records a failed call: the background sync waits an hour from now before it tries again. */
async function markAttempt(db: Db): Promise<void> {
  await db
    .update(instance)
    .set({ lastAttemptAt: sql`now()` })
    .where(eq(instance.singleton, true));
}

/** Verifies and stores what the license server sent, under the lease. */
async function store(
  db: Db,
  call: ServerCall,
  owner: string,
): Promise<LifecycleResult> {
  if (!call.ok) return call;
  const result = await installCert(db, call.grant.cert, {
    renewalToken: call.grant.renewal_token,
    leaseOwner: owner,
    skewSeconds: call.skewSeconds,
  });
  dropLicenseCache();
  if (result.ok) return { ok: true, status: result.status, ran: true };
  if (result.reason === "older_cert" || result.reason === "lease_lost") {
    return { ok: false, reason: result.reason };
  }
  log.warn("license.grant_rejected", { reason: result.reason });
  return { ok: false, reason: "bad_grant" };
}

/** True while the background sync should leave the license server alone after a failed call. */
function retryGateClosed(snapshot: LicenseSnapshot): boolean {
  const last = snapshot.instance.lastAttemptAt;
  return (
    last !== null && Date.now() < last.getTime() + RENEW_RETRY_SECONDS * 1000
  );
}

export interface ActivateOptions {
  /**
   * Activate only when the instance has no valid cert with a renewal token (the env key at start and
   * in the background sync). Without it the call is an explicit request.
   */
  onlyIfNeeded?: boolean;
}

/**
 * Activates this instance with a key or an activation token. Idempotent per (key, instance_id) at the
 * license server. One node at a time (the lease): the others get `busy`. The need is checked again
 * under the lease, so replicas that start together make one call.
 */
export async function activateLicense(
  db: Db,
  credential: { key: string } | { activation_token: string },
  options: ActivateOptions = {},
): Promise<LifecycleResult> {
  const { id } = await touchInstance(db, nowSeconds());
  const run = await withLease(db, async (owner): Promise<LifecycleResult> => {
    if (options.onlyIfNeeded === true) {
      const snapshot = await loadSnapshot(db);
      const payload = await verifiedPayload(snapshot);
      const status = statusOf(snapshot, payload, nowSeconds());
      const covered =
        (status.state === "active" || status.state === "grace") &&
        (await renewalTokenOf(snapshot)) !== null;
      if (covered) {
        return { ok: true, status, ran: false };
      }
    }
    return store(
      db,
      await requestActivate({ ...credential, ...callFields(id) }),
      owner,
    );
  });
  return run.held ? run.value : { ok: false, reason: "busy" };
}

/** True when `last_renewed_at + 7 days <= now` (local clock). */
function renewalDue(snapshot: LicenseSnapshot): boolean {
  const last = snapshot.license?.lastRenewedAt;
  if (last === null || last === undefined) return false;
  return Date.now() >= last.getTime() + RENEW_INTERVAL_SECONDS * 1000;
}

/**
 * Renews the cert with the stored renewal token. `force` is "Renew now"; without it (the background sync) it
 * renews only when due. A failure keeps the cert and the token, and the sync tries again after an hour. A 410
 * (cancelled) keeps the cert too: the state moves to grace and expired by time. Single-flight (lease).
 */
export async function renewLicense(
  db: Db,
  options: { force: boolean },
): Promise<LifecycleResult> {
  const renewed = await renewOnce(db, options);
  const key = process.env.CTXFLOW_LICENSE_KEY?.trim();
  // The server no longer knows the token: the key gets a new pair (activation is idempotent).
  if (
    !renewed.ok &&
    renewed.reason === "invalid_credential" &&
    key !== undefined &&
    key !== ""
  ) {
    return activateLicense(db, { key });
  }
  return renewed;
}

async function renewOnce(
  db: Db,
  options: { force: boolean },
): Promise<LifecycleResult> {
  const { id } = await touchInstance(db, nowSeconds());
  const run = await withLease(db, async (owner): Promise<LifecycleResult> => {
    const snapshot = await loadSnapshot(db);
    const token = await renewalTokenOf(snapshot);
    if (token === null) return { ok: false, reason: "not_activated" };
    if (!options.force && !renewalDue(snapshot)) {
      const status = statusOf(
        snapshot,
        await verifiedPayload(snapshot),
        nowSeconds(),
      );
      return { ok: true, status, ran: false };
    }
    return store(
      db,
      await requestRenew({ renewal_token: token, ...callFields(id) }),
      owner,
    );
  });
  return run.held ? run.value : { ok: false, reason: "busy" };
}

/**
 * One sync cycle: activate from `CTXFLOW_LICENSE_KEY` when the instance has no valid cert with a
 * renewal token, otherwise renew when due. A failed call closes the retry gate for an hour. Started on
 * demand by `syncLicenseInBackground`, never on a schedule.
 */
async function syncLicense(db: Db): Promise<LifecycleResult> {
  const snapshot = await loadSnapshot(db);
  if (retryGateClosed(snapshot)) {
    const status = statusOf(
      snapshot,
      await verifiedPayload(snapshot),
      nowSeconds(),
    );
    return { ok: true, status, ran: false };
  }
  const result = await syncOnce(db);
  // The retry gate is only for the background sync: a failed call waits an hour, explicit requests never do.
  if (
    !result.ok &&
    result.reason !== "busy" &&
    result.reason !== "not_activated"
  ) {
    await markAttempt(db);
  }
  return result;
}

async function syncOnce(db: Db): Promise<LifecycleResult> {
  const key = process.env.CTXFLOW_LICENSE_KEY?.trim();
  if (key !== undefined && key !== "") {
    const activated = await activateLicense(
      db,
      { key },
      { onlyIfNeeded: true },
    );
    if (!activated.ok || activated.ran) return activated;
  }
  const renewed = await renewLicense(db, { force: false });
  if (!renewed.ok && renewed.reason === "not_activated") {
    return { ok: true, status: await readLicenseStatus(db), ran: false };
  }
  return renewed;
}

let envActivation: Promise<void> | undefined;

/**
 * Starts the activation from `CTXFLOW_LICENSE_KEY` once per process or isolate and returns it (undefined
 * when there is no key or it already started). It never throws and never blocks startup: if the license
 * server is down the background sync tries again an hour later. On Workers it must run inside a request scope.
 */
export function startEnvActivation(): Promise<void> | undefined {
  const key = process.env.CTXFLOW_LICENSE_KEY?.trim();
  if (key === undefined || key === "" || envActivation !== undefined) {
    return undefined;
  }
  envActivation = (async () => {
    try {
      const result = await activateLicense(
        useDb(),
        { key },
        { onlyIfNeeded: true },
      );
      if (!result.ok)
        log.warn("license.env_activation_failed", { reason: result.reason });
    } catch (error) {
      log.error("license.env_activation_failed", {}, error);
    }
  })();
  return envActivation;
}

/** How long a started sync blocks a new one on this node, in case it never settled (a cut `waitUntil`). */
const SYNC_STALE_MS = 60_000;

let syncStartedAt = 0;

/** True when the stored license needs a call to the license server: a renewal is due, or the env key has no live cert. */
function syncNeeded(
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

/**
 * On-demand renewal. Called when a request reads the license state from the database (at most once
 * per cache window): if the cert is due for renewal, or `CTXFLOW_LICENSE_KEY` is set and the instance
 * has no live cert, starts `syncLicense` in the background (`waitUntil` of the request scope on
 * Workers, fire and forget on Node). It never blocks or fails the request: errors are logged, the
 * one-hour retry gate (`instance.last_attempt_at`) and the lease keep concurrent requests and nodes
 * from calling the license server together, and a failure never deletes a valid cert.
 */
export function syncLicenseInBackground(
  snapshot: LicenseSnapshot,
  payload: CertPayload | null,
): void {
  if (Date.now() < syncStartedAt + SYNC_STALE_MS) return;
  if (retryGateClosed(snapshot) || !syncNeeded(snapshot, payload)) return;
  syncStartedAt = Date.now();
  background(
    (async () => {
      try {
        const result = await syncLicense(useDb());
        if (!result.ok && result.reason !== "busy") {
          log.warn("license.sync_failed", { reason: result.reason });
        }
      } catch (error) {
        log.error("license.sync_failed", {}, error);
      } finally {
        syncStartedAt = 0;
      }
    })(),
  );
}
