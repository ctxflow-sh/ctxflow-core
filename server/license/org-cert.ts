import { eq, sql } from "drizzle-orm";
import type { CertRejection } from "#shared/license";
import { dropOrgCertCache } from "../entitlements/resolve";
import { licenseIatSeen, orgLicense, organization } from "../db/schema";
import { withTenant } from "../utils/tenant";
import { activeKeyring } from "./keyring";
import { nowSeconds, touchInstance } from "./service";
import { verifyCert } from "./verify";

type Db = ReturnType<typeof useDb>;

export type OrgInstallResult =
  | { ok: true; orgId: string }
  | { ok: false; reason: CertRejection | "older_cert" | "unknown_org" };

/**
 * Verifies an org cert (raw JSON text) and stores it as the license of the org it names. It must
 * verify, have scope `org`, be bound to this instance, and name an org that exists; with
 * `expectOrgId` it must name exactly that org. An `iat` older than the highest one seen for the
 * license is refused (`older_cert`), atomically with the write. The signature is the only
 * authentication a caller needs: nothing else of the request is trusted.
 */
export async function installOrgCert(
  db: Db,
  raw: string,
  expectOrgId?: string,
): Promise<OrgInstallResult> {
  const { id } = await touchInstance(db, nowSeconds());
  const verified = await verifyCert(raw, await activeKeyring(), {
    instanceId: id,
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
  const stored = await withTenant({ tenantId: orgId }, async (tx) => {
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
    if (seen.length === 0) return false;
    await tx
      .insert(orgLicense)
      .values({ orgId, certRaw: raw, licenseId, iat })
      .onConflictDoUpdate({
        target: orgLicense.orgId,
        set: { certRaw: raw, licenseId, iat, updatedAt: sql`now()` },
      });
    return true;
  });
  if (!stored) return { ok: false, reason: "older_cert" };
  dropOrgCertCache(orgId);
  return { ok: true, orgId };
}
