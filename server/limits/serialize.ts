import { sql } from "drizzle-orm";
import type { LimitName } from "#shared/limits";
import type { Entitlements } from "../entitlements/resolve";
import type { TenantTx } from "../utils/tenant";

/**
 * Serializes, per organization, the writers that count a limit before they insert: takes a
 * transaction-scoped advisory lock keyed by organization and limit name, held until the
 * transaction ends. Call it before the count, so concurrent requests cannot all read the same
 * count and pass together. A limit with no value takes no lock.
 */
export async function serializeByLimit(
  tx: TenantTx,
  ent: Entitlements,
  name: LimitName,
  tenantId: string,
): Promise<void> {
  if (ent.limits[name] === undefined) return;
  const key = name + ":" + tenantId;
  await tx.execute(
    sql`select pg_advisory_xact_lock(hashtextextended(${key}, 0))`,
  );
}
