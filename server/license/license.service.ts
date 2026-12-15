import type {
  CertPayload,
  CertRejection,
  LicenseCallFailure,
  LicenseStatus,
} from "#shared/license";
import { dropOrgCertCache } from "../entitlements/source";
import { notFound } from "../errors";
import { log } from "../log";
import { background } from "../utils/request-scope";
import { decrypt, encrypt } from "../utils/secret-box";
import { withTenant } from "../utils/tenant";
import {
  dropLicenseCache,
  getLicenseStatus,
  licenseSourceConfigured,
} from "./cache";
import { requestActivate, requestOrgCert, requestRenew } from "./client";
import type { ServerCall } from "./client";
import { activeKeyring } from "./keyring";
import * as repo from "./license.repo";
import {
  EMPTY_SNAPSHOT,
  licenseEnvConfigured,
  licenseFailure,
  nowSeconds,
  renewalDue,
  retryGateClosed,
  statusOf,
  syncNeeded,
  type LicenseSnapshot,
} from "./license.rules";
import { verifyCert } from "./verify";

/** Build-time constant (see `replace` in `nitro.config.ts`): the version of this build. */
declare const __CTXFLOW_VERSION__: string;

const CALL_FAILED = "License request failed";
const CERT_REJECTED = "Certificate rejected";

/** Reads (and touches) the instance row and the stored license. */
async function loadSnapshot(): Promise<LicenseSnapshot> {
  const instance = await repo.touchInstance(nowSeconds());
  const license = await repo.findInstanceLicense();
  return { instance, license: license ?? null };
}

/**
 * Reads the license state for the hot path. With a license source in the environment, or a stored
 * cert, it is `loadSnapshot` (the clock reading is raised). With neither it only reads: it creates
 * no row and writes nothing, and an instance that never stored a license has the empty snapshot.
 */
export async function readSnapshot(): Promise<LicenseSnapshot> {
  if (licenseEnvConfigured()) return loadSnapshot();
  const license = await repo.findInstanceLicense();
  if (license !== undefined) {
    return { instance: await repo.touchInstance(nowSeconds()), license };
  }
  const row = await repo.findInstance();
  return row === undefined ? EMPTY_SNAPSHOT : { instance: row, license: null };
}

/** Verifies the stored cert of a snapshot; null when there is none or it does not verify. */
async function verifiedPayload(
  snapshot: LicenseSnapshot,
): Promise<CertPayload | null> {
  if (snapshot.license === null) return null;
  const verified = await verifyCert(
    snapshot.license.certRaw,
    await activeKeyring(),
    { instanceId: snapshot.instance.id, scope: "instance" },
  );
  return verified.ok ? verified.payload : null;
}

/** License status of this instance: the stored cert is verified on every read (see `cache.ts` for the hot path). */
async function readLicenseStatus(): Promise<LicenseStatus> {
  const snapshot = await loadSnapshot();
  return statusOf(snapshot, await verifiedPayload(snapshot), nowSeconds());
}

/** Creates the instance row if it does not exist yet (an admin looking at the page creates it) and returns the fresh status. */
export async function initializeInstance(): Promise<LicenseStatus> {
  await repo.touchInstance(nowSeconds());
  dropLicenseCache();
  return getLicenseStatus();
}

/** Encrypts a renewal token with the app secret (`BETTER_AUTH_SECRET`); stored as is when there is none. */
async function sealToken(token: string): Promise<string> {
  const secret = process.env.BETTER_AUTH_SECRET;
  return secret === undefined || secret === "" ? token : encrypt(token, secret);
}

/**
 * The renewal token of a stored license, decrypted. Null when there is none or it cannot be decrypted
 * (the app secret changed): the instance then activates again with its key, or falls through grace by time.
 */
async function renewalTokenOf(
  snapshot: LicenseSnapshot,
): Promise<string | null> {
  const stored = snapshot.license?.renewalToken;
  if (stored === null || stored === undefined) return null;
  const secret = process.env.BETTER_AUTH_SECRET;
  if (secret === undefined || secret === "") return stored;
  return decrypt(stored, secret);
}

type InstallResult =
  | { ok: true; status: LicenseStatus }
  | { ok: false; reason: CertRejection | "older_cert" | "lease_lost" };

/** A cert received from the license server, stored together with its renewal token. */
interface Grant {
  renewalToken: string;
  /** Owner of the lease the write is guarded by: the cert is stored only while it still holds it. */
  leaseOwner: string;
  skewSeconds: number | null;
}

/**
 * Verifies a cert and stores it as the license of the instance. A cert with an `iat` older than the
 * stored one of the same license is refused (`older_cert`), so a cert from before a plan downgrade
 * cannot be pasted back. An invalid cert changes nothing. With a `grant` (a cert from the license
 * server) the renewal token is stored too, the renewal clock restarts, and the write happens in
 * one transaction guarded by `lock_owner` (`lease_lost` when another node took the lease).
 */
async function installCert(raw: string, grant?: Grant): Promise<InstallResult> {
  const { id } = await repo.touchInstance(nowSeconds());
  const verified = await verifyCert(raw, await activeKeyring(), {
    instanceId: id,
    scope: "instance",
  });
  if (!verified.ok) return { ok: false, reason: verified.reason };
  const { license_id: licenseId, iat } = verified.payload;
  const storedToken =
    grant === undefined ? null : await sealToken(grant.renewalToken);
  const written = await repo.storeInstanceCert({
    raw,
    licenseId,
    iat,
    storedToken,
    grant:
      grant === undefined
        ? undefined
        : {
            leaseOwner: grant.leaseOwner,
            skewSeconds: grant.skewSeconds,
          },
  });
  if (written !== "ok") return { ok: false, reason: written };
  return { ok: true, status: await readLicenseStatus() };
}

let envCert: Promise<void> | undefined;

/**
 * Installs the cert of `CTXFLOW_LICENSE_CERT` (raw JSON text), once per process or isolate. An invalid
 * or older cert is logged and ignored: the instance keeps what it had, it never fails to start. On
 * Workers it must run inside a request scope (a DB client), so it is called from a middleware.
 */
export function installEnvCert(): Promise<void> {
  const raw = process.env.CTXFLOW_LICENSE_CERT?.trim();
  if (raw === undefined || raw === "") return Promise.resolve();
  envCert ??= (async () => {
    try {
      const result = await installCert(raw);
      if (!result.ok) {
        log.warn("license.env_cert_rejected", { reason: result.reason });
      }
    } catch (error) {
      // Try again on the next call (the database may not have been reachable).
      envCert = undefined;
      log.error("license.env_cert_failed", {}, error);
    }
  })();
  return envCert;
}

/**
 * Runs `fn` while holding the lease on the license server calls, or returns `{ held: false }` when
 * another node holds it. Nothing here runs inside a transaction: Hyperdrive pools by transaction and
 * the HTTP call must not sit in one. `fn` gets the owner token; the writes it makes must be guarded
 * by `lock_owner = owner`. The instance row must exist.
 */
async function withLease<T>(
  fn: (owner: string) => Promise<T>,
): Promise<{ held: true; value: T } | { held: false }> {
  const owner = await repo.acquireLease();
  if (owner === null) return { held: false };
  try {
    return { held: true, value: await fn(owner) };
  } finally {
    // A failed release only means the lease runs out by its deadline.
    await repo
      .releaseLease(owner)
      .catch((error: unknown) =>
        log.error("license.lease_release_failed", {}, error),
      );
  }
}

/** Stores a cert pasted by an instance admin, under the lease so it cannot land between a renewal's call and its write. Throws the refusal. */
export async function installInstanceCert(raw: string): Promise<LicenseStatus> {
  await repo.touchInstance(nowSeconds());
  const run = await withLease(() => installCert(raw));
  if (!run.held) throw licenseFailure("busy", CALL_FAILED);
  const result = run.value;
  dropLicenseCache();
  if (!result.ok) throw licenseFailure(result.reason, CERT_REJECTED);
  return result.status;
}

/**
 * Verifies an org cert (raw JSON text) and stores it as the license of the org it names. It must
 * verify, have scope `org`, be bound to this instance, and name an org that exists; with
 * `expectOrgId` it must name exactly that org. An `iat` older than the highest one seen for the
 * license is refused (`older_cert`), atomically with the write, and so is one older than the cert the
 * org already holds (a cert of a previous license cannot replace a newer one). The signature is the
 * only authentication a caller needs, so nothing is written before it verifies: the instance id is
 * read, not created. Throws the refusal (`LICENSE_REJECTED`, or `LICENSE_CONFLICT` for `older_cert`).
 */
export async function installOrgCert(
  raw: string,
  expectOrgId?: string,
): Promise<{ orgId: string }> {
  const instanceId = await repo.readInstanceId();
  if (instanceId === null)
    throw licenseFailure("not_initialized", CERT_REJECTED);
  const verified = await verifyCert(raw, await activeKeyring(), {
    instanceId,
    scope: "org",
    orgId: expectOrgId,
  });
  if (!verified.ok) throw licenseFailure(verified.reason, CERT_REJECTED);
  const { payload } = verified;
  if (payload.scope !== "org")
    throw licenseFailure("wrong_scope", CERT_REJECTED);
  const orgId = payload.org_id;
  if (!(await repo.orgExists(orgId))) {
    throw licenseFailure("unknown_org", CERT_REJECTED);
  }
  const { license_id: licenseId, iat } = payload;
  // The throw inside rolls the transaction back.
  await withTenant({ tenantId: orgId }, async (uow) => {
    // Same high-water `iat` per license as the instance cert.
    const seen = await repo.recordIat(uow, licenseId, iat);
    // And never older than the cert this org holds, whatever license it came from.
    const written = await repo.upsertOrgCert(uow, {
      orgId,
      raw,
      licenseId,
      iat,
    });
    if (!seen || !written) throw licenseFailure("older_cert", CERT_REJECTED);
  });
  dropOrgCertCache(orgId);
  return { orgId };
}

/**
 * Asks the license server for the cert of an organization and stores it. Throws `NOT_FOUND` when
 * the instance has no license source (nothing is written, the license server is not called);
 * `orgHasCert` says whether the org already holds a cert.
 */
export async function refreshOrgCert(
  tenantId: string,
  orgHasCert: boolean,
): Promise<{ orgId: string }> {
  if (!(await licenseSourceConfigured(orgHasCert))) throw notFound();
  const { id } = await repo.touchInstance(nowSeconds());
  const call = await requestOrgCert(id, tenantId);
  if (!call.ok) throw licenseFailure(call.reason, CALL_FAILED);
  return installOrgCert(call.cert, tenantId);
}

// ---- Lifecycle: activation, renewal and the background sync.

/**
 * `ran` is false when nothing needed doing (the cert is fresh, or another node already did it).
 * Activation and renewal never fail with `not_found`: that is the answer for an org cert only.
 */
type LifecycleResult =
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

/** Verifies and stores what the license server sent, under the lease. */
async function store(
  call: ServerCall,
  owner: string,
): Promise<LifecycleResult> {
  if (!call.ok) return call;
  const result = await installCert(call.grant.cert, {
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

interface ActivateOptions {
  /**
   * Activate only when the instance has no valid cert with a renewal token (the env key at start and
   * in the background sync). Without it the call is an explicit request.
   */
  onlyIfNeeded?: boolean;
  /** Refuse (`replace_required`) when the instance already holds a license: the caller did not confirm a replacement. */
  refuseReplace?: boolean;
}

/**
 * Activates this instance with a key or an activation token. Idempotent per (key, instance_id) at the
 * license server. One node at a time (the lease): the others get `busy`. The need is checked again
 * under the lease, so replicas that start together make one call.
 */
async function activateLicense(
  credential: { key: string } | { activation_token: string },
  options: ActivateOptions = {},
): Promise<LifecycleResult> {
  const { id } = await repo.touchInstance(nowSeconds());
  const run = await withLease(async (owner): Promise<LifecycleResult> => {
    if (options.onlyIfNeeded === true) {
      const snapshot = await loadSnapshot();
      const payload = await verifiedPayload(snapshot);
      const status = statusOf(snapshot, payload, nowSeconds());
      const covered =
        (status.state === "active" || status.state === "grace") &&
        (await renewalTokenOf(snapshot)) !== null;
      if (covered) {
        return { ok: true, status, ran: false };
      }
    }
    if (options.refuseReplace === true) {
      const snapshot = await loadSnapshot();
      const status = statusOf(
        snapshot,
        await verifiedPayload(snapshot),
        nowSeconds(),
      );
      if (status.state !== "unlicensed") {
        return { ok: false, reason: "replace_required" };
      }
    }
    return store(
      await requestActivate({ ...credential, ...callFields(id) }),
      owner,
    );
  });
  return run.held ? run.value : { ok: false, reason: "busy" };
}

/**
 * Activates on the request of an instance admin. Throws the failure. An instance that already holds
 * a license is refused (`replace_required`) unless the admin confirmed with `replace`.
 */
export async function activateInstance(
  credential: { key: string } | { activation_token: string },
  options: { replace: boolean },
): Promise<LicenseStatus> {
  const result = await activateLicense(credential, {
    refuseReplace: !options.replace,
  });
  if (!result.ok) throw licenseFailure(result.reason, CALL_FAILED);
  return result.status;
}

async function renewOnce(options: {
  force: boolean;
}): Promise<LifecycleResult> {
  const { id } = await repo.touchInstance(nowSeconds());
  const run = await withLease(async (owner): Promise<LifecycleResult> => {
    const snapshot = await loadSnapshot();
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
      await requestRenew({ renewal_token: token, ...callFields(id) }),
      owner,
    );
  });
  return run.held ? run.value : { ok: false, reason: "busy" };
}

/**
 * Renews the cert with the stored renewal token. `force` is "Renew now"; without it (the background sync) it
 * renews only when due. A failure keeps the cert and the token, and the sync tries again after an hour. A 410
 * (cancelled) keeps the cert too: the state moves to grace and expired by time. Single-flight (lease).
 */
async function renewLicense(options: {
  force: boolean;
}): Promise<LifecycleResult> {
  const renewed = await renewOnce(options);
  const key = process.env.CTXFLOW_LICENSE_KEY?.trim();
  // The server no longer knows the token: the key gets a new pair (activation is idempotent).
  if (
    !renewed.ok &&
    renewed.reason === "invalid_credential" &&
    key !== undefined &&
    key !== ""
  ) {
    return activateLicense({ key });
  }
  return renewed;
}

/** Renews now, on the request of an instance admin. Throws the failure. */
export async function renewInstance(): Promise<LicenseStatus> {
  const result = await renewLicense({ force: true });
  if (!result.ok) throw licenseFailure(result.reason, CALL_FAILED);
  return result.status;
}

async function syncOnce(): Promise<LifecycleResult> {
  const key = process.env.CTXFLOW_LICENSE_KEY?.trim();
  if (key !== undefined && key !== "") {
    const activated = await activateLicense({ key }, { onlyIfNeeded: true });
    if (!activated.ok || activated.ran) return activated;
  }
  const renewed = await renewLicense({ force: false });
  if (!renewed.ok && renewed.reason === "not_activated") {
    return { ok: true, status: await readLicenseStatus(), ran: false };
  }
  return renewed;
}

/**
 * One sync cycle: activate from `CTXFLOW_LICENSE_KEY` when the instance has no valid cert with a
 * renewal token, otherwise renew when due. A failed call closes the retry gate for an hour. Started on
 * demand by `syncLicenseInBackground`, never on a schedule.
 */
async function syncLicense(): Promise<LifecycleResult> {
  const snapshot = await loadSnapshot();
  if (retryGateClosed(snapshot)) {
    const status = statusOf(
      snapshot,
      await verifiedPayload(snapshot),
      nowSeconds(),
    );
    return { ok: true, status, ran: false };
  }
  const result = await syncOnce();
  // The retry gate is only for the background sync: a failed call waits an hour, explicit requests never do.
  if (
    !result.ok &&
    result.reason !== "busy" &&
    result.reason !== "not_activated"
  ) {
    await repo.markAttempt();
  }
  return result;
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
      const result = await activateLicense({ key }, { onlyIfNeeded: true });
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
        const result = await syncLicense();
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
