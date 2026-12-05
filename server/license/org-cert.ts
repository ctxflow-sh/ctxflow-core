import { eq, sql } from "drizzle-orm";
import type { CertRejection } from "#shared/license";
import { dropOrgCertCache } from "../entitlements/resolve";
import { licenseIatSeen, orgLicense, organization } from "../db/schema";
import { withTenant } from "../utils/tenant";
import { activeKeyring } from "./keyring";
import { readInstanceId } from "./service";
import { verifyCert } from "./verify";

type Db = ReturnType<typeof useDb>;

export type OrgInstallResult =
  | { ok: true; orgId: string }
  | {
      ok: false;
      reason: CertRejection | "older_cert" | "unknown_org" | "not_initialized";
    };

/** Thrown inside the write transaction to roll it back when the cert is older than what is stored. */
class OlderCert extends Error {}

/**
 * Verifies an org cert (raw JSON text) and stores it as the license of the org it names. It must
 * verify, have scope `org`, be bound to this instance, and name an org that exists; with
 * `expectOrgId` it must name exactly that org. An `iat` older than the highest one seen for the
 * license is refused (`older_cert`), atomically with the write, and so is one older than the cert the
 * org already holds (a cert of a previous license cannot replace a newer one). The signature is the
 * only authentication a caller needs, so nothing is written before it verifies: the instance id is
 * read, not created.
 */
export async function installOrgCert(
  db: Db,
  raw: string,
  expectOrgId?: string,
): Promise<OrgInstallResult> {
  const instanceId = await readInstanceId(db);
  if (instanceId === null) return { ok: false, reason: "not_initialized" };
  const verified = await verifyCert(raw, await activeKeyring(), {
    instanceId,
    scope: "org",
    orgId: expectOrgId,
  });
  if (!verified.ok) return { ok: false, reason: verified.reason };
  const { payload } = verified;
  if (payload.scope !== "org") return { ok: false, reason: "wrong_scope" };
  const orgId = payload.org_id;
  const [known] = await db
    .select({ id: organization.id })
    .from(organization)
    .where(eq(organization.id, orgId));
  if (!known) return { ok: false, reason: "unknown_org" };
  const { license_id: licenseId, iat } = payload;
  try {
    await withTenant({ tenantId: orgId }, async (tx) => {
      // Same high-water `iat` per license as the instance cert.
      const seen = await tx
        .insert(licenseIatSeen)
        .values({ licenseId, maxIat: iat })
        .onConflictDoUpdate({
          target: licenseIatSeen.licenseId,
          set: { maxIat: iat },
          setWhere: sql`${licenseIatSeen.maxIat} <= ${iat}`,
        })
        .returning({ licenseId: licenseIatSeen.licenseId });
      // And never older than the cert this org holds, whatever license it came from.
      const written = await tx
        .insert(orgLicense)
        .values({ orgId, certRaw: raw, licenseId, iat })
        .onConflictDoUpdate({
          target: orgLicense.orgId,
          set: { certRaw: raw, licenseId, iat, updatedAt: sql`now()` },
          setWhere: sql`${orgLicense.iat} <= ${iat}`,
        })
        .returning({ orgId: orgLicense.orgId });
      if (seen.length === 0 || written.length === 0) throw new OlderCert();
    });
  } catch (error) {
    if (error instanceof OlderCert) return { ok: false, reason: "older_cert" };
    throw error;
  }
  dropOrgCertCache(orgId);
  return { ok: true, orgId };
}
