import { eq } from "drizzle-orm";
import { orgLicense } from "../db/schema";
import { dbOf, type Tx } from "../utils/tenant";

/** The stored cert text of an organization; null when it has none. */
export async function orgCertRaw(
  uow: Tx,
  orgId: string,
): Promise<string | null> {
  const [row] = await dbOf(uow)
    .select({ certRaw: orgLicense.certRaw })
    .from(orgLicense)
    .where(eq(orgLicense.orgId, orgId));
  return row?.certRaw ?? null;
}
