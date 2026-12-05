import { eq, sql } from "drizzle-orm";
import type { CertRejection, LicenseStatus } from "#shared/license";
import { instance, instanceLicense } from "../db/schema";
import { activeKeyring } from "./keyring";
import { licenseState } from "./state";
import { verifyCert } from "./verify";

type Db = ReturnType<typeof useDb>;

/** Seconds since the epoch, from the clock of this node. */
const nowSeconds = (): number => Math.floor(Date.now() / 1000);

/**
 * The id and the highest clock reading of this instance. The row is created by the first caller
 * (`on conflict do nothing`), so every replica reads the same id; the reading is raised to `now`
 * in the same statement, never lowered.
 */
async function touchInstance(
  db: Db,
  now: number,
): Promise<{ id: string; maxSeenNow: number }> {
  await db
    .insert(instance)
    .values({ id: `inst_${crypto.randomUUID().replaceAll("-", "")}` })
    .onConflictDoNothing();
  const [row] = await db
    .update(instance)
    .set({ maxSeenNow: sql`greatest(${instance.maxSeenNow}, ${now})` })
    .where(eq(instance.singleton, true))
    .returning({ id: instance.id, maxSeenNow: instance.maxSeenNow });
  if (!row) throw new Error("instance row missing after insert");
  return row;
}

/** License status of this instance: the stored cert is verified on every read. */
export async function readLicenseStatus(db: Db): Promise<LicenseStatus> {
  const now = nowSeconds();
  const { id, maxSeenNow } = await touchInstance(db, now);
  const [stored] = await db.select().from(instanceLicense);
  const verified = stored
    ? await verifyCert(stored.certRaw, activeKeyring(), { instanceId: id })
    : null;
  const payload = verified?.ok ? verified.payload : null;
  const { state, subEndWarning } = licenseState(payload, now, maxSeenNow);
  return {
    state,
    instanceId: id,
    mode: payload?.mode ?? null,
    plan: payload?.plan ?? null,
    features: payload?.features ?? [],
    exp: payload?.exp ?? null,
    subEnd: payload?.sub_end ?? null,
    subEndWarning,
  };
}

export type InstallResult =
  | { ok: true; status: LicenseStatus }
  | { ok: false; reason: CertRejection | "older_cert" };

/**
 * Verifies a cert and stores it as the license of the instance. A cert with an `iat` older than the
 * stored one of the same license is refused (`older_cert`), so a cert from before a plan downgrade
 * cannot be pasted back. An invalid cert changes nothing.
 */
export async function installCert(db: Db, raw: string): Promise<InstallResult> {
  const { id } = await touchInstance(db, nowSeconds());
  const verified = await verifyCert(raw, activeKeyring(), { instanceId: id });
  if (!verified.ok) return { ok: false, reason: verified.reason };
  const { license_id: licenseId, iat } = verified.payload;
  // Atomic: the update applies only when the new cert is not older than the stored one.
  const written = await db
    .insert(instanceLicense)
    .values({ certRaw: raw, licenseId, iat })
    .onConflictDoUpdate({
      target: instanceLicense.singleton,
      set: {
        certRaw: raw,
        licenseId,
        iat,
        // A renewal token belongs to one license.
        renewalToken: sql`case when ${instanceLicense.licenseId} = ${licenseId} then ${instanceLicense.renewalToken} else null end`,
        updatedAt: sql`now()`,
      },
      setWhere: sql`${instanceLicense.licenseId} <> ${licenseId} or ${instanceLicense.iat} <= ${iat}`,
    })
    .returning({ licenseId: instanceLicense.licenseId });
  if (written.length === 0) return { ok: false, reason: "older_cert" };
  return { ok: true, status: await readLicenseStatus(db) };
}
