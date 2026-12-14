import { and, eq, gt, isNull, lt, or, sql } from "drizzle-orm";
import {
  instance,
  instanceLicense,
  licenseIatSeen,
  orgLicense,
  organization,
} from "../db/schema";
import { useDb } from "../utils/db";
import { dbOf, type Tx } from "../utils/tenant";

/**
 * All the I/O of the license module. The instance tables are not tenant tables: nothing here runs
 * in `withTenant` except the org cert write, which gets its `Tx`. The rest runs on the plain
 * connection, outside any transaction (Hyperdrive pools by transaction and a call to the license
 * server must not sit in one), except `storeInstanceCert`, which is one transaction.
 */

type Db = ReturnType<typeof useDb>;
type InstanceRow = typeof instance.$inferSelect;
type LicenseRow = typeof instanceLicense.$inferSelect;

/** Raises the high-water `iat` of a license; false when `iat` is older than the one already seen. */
async function raiseIat(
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

/**
 * The instance row, created by the first caller (`on conflict do nothing`) so every replica reads
 * the same id. The clock reading is raised to `now` in the same statement, never lowered.
 */
export async function touchInstance(now: number): Promise<InstanceRow> {
  const db = useDb();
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

/** The instance row, read without writing; undefined before the first start created it. */
export async function findInstance(): Promise<InstanceRow | undefined> {
  const [row] = await useDb().select().from(instance);
  return row;
}

/** The instance id, read without writing; null before the first start created the row. */
export async function readInstanceId(): Promise<string | null> {
  const [row] = await useDb().select({ id: instance.id }).from(instance);
  return row?.id ?? null;
}

/** The stored cert of the instance, if any. */
export async function findInstanceLicense(): Promise<LicenseRow | undefined> {
  const [row] = await useDb().select().from(instanceLicense);
  return row;
}

/** Records a failed call: the background sync waits an hour from now before it tries again. */
export async function markAttempt(): Promise<void> {
  await useDb()
    .update(instance)
    .set({ lastAttemptAt: sql`now()` })
    .where(eq(instance.singleton, true));
}

/**
 * Takes the lease on the license server calls for 2 minutes and returns its owner token, or null
 * when another node holds it. The lease is a row with a deadline, not an advisory lock. The
 * instance row must exist.
 */
export async function acquireLease(): Promise<string | null> {
  const owner = crypto.randomUUID();
  const taken = await useDb()
    .update(instance)
    .set({ lockUntil: sql`now() + interval '2 minutes'`, lockOwner: owner })
    .where(
      and(
        eq(instance.singleton, true),
        or(isNull(instance.lockUntil), lt(instance.lockUntil, sql`now()`)),
      ),
    )
    .returning({ id: instance.id });
  return taken.length === 0 ? null : owner;
}

/** Releases the lease of `owner`; a no-op when it no longer holds it. */
export async function releaseLease(owner: string): Promise<void> {
  await useDb()
    .update(instance)
    .set({ lockUntil: null, lockOwner: null })
    .where(and(eq(instance.singleton, true), eq(instance.lockOwner, owner)));
}

/** A cert received from the license server, stored together with its renewal token. */
export interface GrantWrite {
  /** The renewal token, already sealed for storage. */
  renewalToken: string | null;
  /** Owner of the lease the write is guarded by: the cert is stored only while it still holds it. */
  leaseOwner: string;
  skewSeconds: number | null;
}

/**
 * Stores a verified cert as the license of the instance, in one transaction. The high-water `iat`
 * of the license is raised first: older than it is refused (`older_cert`), whatever was stored
 * since. With a `grant` the renewal token is stored too, the renewal clock restarts, and the write
 * is guarded by `lock_owner` (`lease_lost` when another node took the lease).
 */
export async function storeInstanceCert(input: {
  raw: string;
  licenseId: string;
  iat: number;
  storedToken: string | null;
  grant?: GrantWrite;
}): Promise<"ok" | "older_cert" | "lease_lost"> {
  const { raw, licenseId, iat, storedToken, grant } = input;
  return useDb().transaction(async (tx) => {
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
    if (!(await raiseIat(tx, licenseId, iat))) return "older_cert" as const;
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
}

/** True when the organization exists. */
export async function orgExists(orgId: string): Promise<boolean> {
  const [known] = await useDb()
    .select({ id: organization.id })
    .from(organization)
    .where(eq(organization.id, orgId));
  return known !== undefined;
}

/** Raises the high-water `iat` of a license inside the org write transaction; false when `iat` is older. */
export function recordIat(
  uow: Tx,
  licenseId: string,
  iat: number,
): Promise<boolean> {
  return raiseIat(dbOf(uow), licenseId, iat);
}

/** Stores the org cert unless the org holds a newer one (never older than what it holds, whatever license it came from); false when refused. */
export async function upsertOrgCert(
  uow: Tx,
  input: { orgId: string; raw: string; licenseId: string; iat: number },
): Promise<boolean> {
  const { orgId, raw, licenseId, iat } = input;
  const written = await dbOf(uow)
    .insert(orgLicense)
    .values({ orgId, certRaw: raw, licenseId, iat })
    .onConflictDoUpdate({
      target: orgLicense.orgId,
      set: { certRaw: raw, licenseId, iat, updatedAt: sql`now()` },
      setWhere: sql`${orgLicense.iat} <= ${iat}`,
    })
    .returning({ orgId: orgLicense.orgId });
  return written.length > 0;
}
