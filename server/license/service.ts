import { useDb } from "../utils/db";
import { and, eq, gt, sql } from "drizzle-orm";
import {
  CLOCK_SKEW_WARNING_SECONDS,
  type CertPayload,
  type CertRejection,
  type LicenseStatus,
} from "#shared/license";
import { log } from "../log";
import { decrypt, encrypt } from "../utils/secret-box";
import { instance, instanceLicense, licenseIatSeen } from "../db/schema";
import { activeKeyring } from "./keyring";
import { licenseState } from "./state";
import { verifyCert } from "./verify";

type Db = ReturnType<typeof useDb>;

/** Raises the high-water `iat` of a license; false when `iat` is older than the one already seen. */
export async function recordIat(
  db: Pick<Db, "insert">,
  licenseId: string,
  iat: number,
): Promise<boolean> {
  const seen = await db
    .insert(licenseIatSeen)
    .values({ licenseId, maxIat: iat })
    .onConflictDoUpdate({
      target: licenseIatSeen.licenseId,
      set: { maxIat: iat },
      setWhere: sql`${licenseIatSeen.maxIat} <= ${iat}`,
    })
    .returning({ licenseId: licenseIatSeen.licenseId });
  return seen.length > 0;
}

/** Seconds since the epoch, from the clock of this node. */
export const nowSeconds = (): number => Math.floor(Date.now() / 1000);

/** Epoch seconds of a database timestamp. */
const toSeconds = (at: Date | null): number | null =>
  at === null ? null : Math.floor(at.getTime() / 1000);

type InstanceRow = typeof instance.$inferSelect;
type LicenseRow = typeof instanceLicense.$inferSelect;

/**
 * The instance row, created by the first caller (`on conflict do nothing`) so every replica reads
 * the same id. The clock reading is raised to `now` in the same statement, never lowered.
 */
export async function touchInstance(db: Db, now: number): Promise<InstanceRow> {
  await db
    .insert(instance)
    .values({ id: `inst_${crypto.randomUUID().replaceAll("-", "")}` })
    .onConflictDoNothing();
  const [row] = await db
    .update(instance)
    .set({ maxSeenNow: sql`greatest(${instance.maxSeenNow}, ${now})` })
    .where(eq(instance.singleton, true))
    .returning();
  if (!row) throw new Error("instance row missing after insert");
  return row;
}

/** What the database holds about the license: the instance row and the stored cert, if any. */
export interface LicenseSnapshot {
  instance: InstanceRow;
  license: LicenseRow | null;
}

/** The instance id, read without writing; null before the first start created the row. */
export async function readInstanceId(db: Db): Promise<string | null> {
  const [row] = await db.select({ id: instance.id }).from(instance);
  return row?.id ?? null;
}

/** True when the environment names a license source: a license key or an explicit license server URL. */
export function licenseEnvConfigured(): boolean {
  return (
    (process.env.CTXFLOW_LICENSE_KEY?.trim() ?? "") !== "" ||
    (process.env.CTXFLOW_LICENSE_SERVER_URL?.trim() ?? "") !== ""
  );
}

/** The snapshot of an instance that never stored a license: no id yet (`""`), no clock reading, no cert. */
const EMPTY_SNAPSHOT: LicenseSnapshot = {
  instance: {
    singleton: true,
    id: "",
    maxSeenNow: 0,
    lockUntil: null,
    lockOwner: null,
    createdAt: new Date(0),
    lastAttemptAt: null,
    clockSkewSeconds: null,
  },
  license: null,
};

/**
 * Reads the license state for the hot path. With a license source in the environment, or a stored
 * cert, it is `loadSnapshot` (the clock reading is raised). With neither it only reads: it creates
 * no row and writes nothing, and an instance that never stored a license has the empty snapshot.
 */
export async function readSnapshot(db: Db): Promise<LicenseSnapshot> {
  if (licenseEnvConfigured()) return loadSnapshot(db);
  const [license] = await db.select().from(instanceLicense);
  if (license !== undefined) {
    return { instance: await touchInstance(db, nowSeconds()), license };
  }
  const [row] = await db.select().from(instance);
  return row === undefined ? EMPTY_SNAPSHOT : { instance: row, license: null };
}

/** Reads (and touches) the instance row and the stored license. */
export async function loadSnapshot(db: Db): Promise<LicenseSnapshot> {
  const row = await touchInstance(db, nowSeconds());
  const [license] = await db.select().from(instanceLicense);
  return { instance: row, license: license ?? null };
}

/** Verifies the stored cert of a snapshot; null when there is none or it does not verify. */
export async function verifiedPayload(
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

/** License status of this instance: the stored cert is verified on every read (see `cache.ts` for the hot path). */
export async function readLicenseStatus(db: Db): Promise<LicenseStatus> {
  const snapshot = await loadSnapshot(db);
  return statusOf(snapshot, await verifiedPayload(snapshot), nowSeconds());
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
export async function renewalTokenOf(
  snapshot: LicenseSnapshot,
): Promise<string | null> {
  const stored = snapshot.license?.renewalToken;
  if (stored === null || stored === undefined) return null;
  const secret = process.env.BETTER_AUTH_SECRET;
  if (secret === undefined || secret === "") return stored;
  return decrypt(stored, secret);
}

export type InstallResult =
  | { ok: true; status: LicenseStatus }
  | { ok: false; reason: CertRejection | "older_cert" | "lease_lost" };

/** A cert received from the license server, stored together with its renewal token. */
export interface Grant {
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
export async function installCert(
  db: Db,
  raw: string,
  grant?: Grant,
): Promise<InstallResult> {
  const { id } = await touchInstance(db, nowSeconds());
  const verified = await verifyCert(raw, await activeKeyring(), {
    instanceId: id,
    scope: "instance",
  });
  if (!verified.ok) return { ok: false, reason: verified.reason };
  const { license_id: licenseId, iat } = verified.payload;
  const storedToken =
    grant === undefined ? null : await sealToken(grant.renewalToken);
  const written = await db.transaction(async (tx) => {
    if (grant !== undefined) {
      const held = await tx
        .update(instance)
        .set({
          lastAttemptAt: null,
          clockSkewSeconds: grant.skewSeconds ?? instance.clockSkewSeconds,
        })
        .where(
          and(
            eq(instance.singleton, true),
            eq(instance.lockOwner, grant.leaseOwner),
            gt(instance.lockUntil, sql`now()`),
          ),
        )
        .returning({ id: instance.id });
      if (held.length === 0) return "lease_lost" as const;
    }
    // The high-water `iat` of the license: older than it is refused, whatever was stored since.
    if (!(await recordIat(tx, licenseId, iat))) return "older_cert" as const;
    const renewal =
      grant === undefined
        ? {
            // A renewal token belongs to one license.
            renewalToken: sql`case when ${instanceLicense.licenseId} = ${licenseId} then ${instanceLicense.renewalToken} else null end`,
            lastRenewedAt: sql`case when ${instanceLicense.licenseId} = ${licenseId} then ${instanceLicense.lastRenewedAt} else null end`,
          }
        : { renewalToken: storedToken, lastRenewedAt: sql`now()` };
    await tx
      .insert(instanceLicense)
      .values({
        certRaw: raw,
        licenseId,
        iat,
        renewalToken: storedToken,
        lastRenewedAt: grant === undefined ? null : sql`now()`,
      })
      .onConflictDoUpdate({
        target: instanceLicense.singleton,
        set: {
          certRaw: raw,
          licenseId,
          iat,
          ...renewal,
          updatedAt: sql`now()`,
        },
      });
    return "ok" as const;
  });
  if (written !== "ok") return { ok: false, reason: written };
  return { ok: true, status: await readLicenseStatus(db) };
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
      const result = await installCert(useDb(), raw);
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
