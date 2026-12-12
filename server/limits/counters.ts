import { sql } from "drizzle-orm";
import { usageCounter } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { utcMonthStart } from "#shared/limits";

/**
 * Usage counters written by the ledger append. Kept apart from `usage.ts` (which reads the effective
 * limits, so it pulls the entitlements and the license), so that the append, and every tool that
 * imports it such as `pnpm span:rebuild`, does not.
 */

/** `YYYY-MM-DD` of a UTC instant, the value of a `date` column. */
export const dateOf = (at: Date): string => at.toISOString().slice(0, 10);

/**
 * Adds `spans` to the month counter of a chain. Call it inside the append transaction, after the
 * head row is locked: the counter row is per environment, so the chain lock already serializes
 * its writers and the upsert adds no contention.
 */
export async function countSpans(
  tx: TenantTx,
  ctx: LedgerContext,
  at: Date,
  spans: number,
): Promise<void> {
  await tx
    .insert(usageCounter)
    .values({ ...ctx, month: dateOf(utcMonthStart(at)), spans })
    .onConflictDoUpdate({
      target: [
        usageCounter.tenantId,
        usageCounter.projectId,
        usageCounter.environmentId,
        usageCounter.month,
      ],
      set: { spans: sql`${usageCounter.spans} + excluded.spans` },
    });
}
