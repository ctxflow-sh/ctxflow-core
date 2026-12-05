import { and, eq, gte, lt, sql } from "drizzle-orm";
import { limitCounter, usageCounter } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { withTenant, type TenantTx } from "../utils/tenant";
import {
  nextUtcMonthStart,
  utcMonthStart,
  type LimitName,
} from "#shared/limits";
import { getOrgLimit, orgEntitlements } from "../entitlements/resolve";
import { logLine } from "../log";

/** `YYYY-MM-DD` of a UTC instant, the value of a `date` column. */
const dateOf = (at: Date): string => at.toISOString().slice(0, 10);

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

/** Spans an organization ingested in the UTC month of `at` (sum of its environment counters). */
export function monthSpans(tenantId: string, at: Date): Promise<number> {
  return withTenant({ tenantId }, async (tx) => {
    const [row] = await tx
      .select({ total: sql<string>`coalesce(sum(${usageCounter.spans}), 0)` })
      .from(usageCounter)
      .where(
        and(
          eq(usageCounter.tenantId, tenantId),
          gte(usageCounter.month, dateOf(utcMonthStart(at))),
          lt(usageCounter.month, dateOf(nextUtcMonthStart(at))),
        ),
      );
    return Number(row?.total ?? 0);
  });
}

/** Spans at which ingest stops (`spans.per_month` x `spans.hard_cap_factor`) given effective limits, or null (no cap). */
export function hardCapOf(
  limits: Readonly<Record<string, number>>,
): number | null {
  const quota = limits["spans.per_month"];
  const factor = limits["spans.hard_cap_factor"];
  return quota === undefined || factor === undefined
    ? null
    : Math.ceil(quota * factor);
}

/**
 * Hard cap of an organization, from its effective limits (license first, then configuration), or
 * null (no cap). Ingest fails open: an invalid configured value counts as unset and a failed
 * license read is logged and counts as no cap, because ingest must not drop data on an error.
 */
export async function hardCap(tenantId: string): Promise<number | null> {
  try {
    return hardCapOf((await orgEntitlements(tenantId)).limits);
  } catch (error) {
    logLine(
      "error",
      "limits: could not read the limits, no hard cap",
      {},
      error,
    );
    return null;
  }
}

/** Units of the named per-day limit already used by an organization on the UTC day of `at`. Reads only. */
export async function dailyUsed(
  tenantId: string,
  name: LimitName,
  at: Date,
): Promise<number> {
  const [row] = await withTenant({ tenantId }, (tx) =>
    tx
      .select({ used: limitCounter.used })
      .from(limitCounter)
      .where(
        and(
          eq(limitCounter.tenantId, tenantId),
          eq(limitCounter.name, name),
          eq(limitCounter.period, dateOf(at)),
        ),
      ),
  );
  return row?.used ?? 0;
}

/**
 * Takes one unit of the named per-day limit of an organization, atomically (one conditional
 * upsert: concurrent callers cannot pass the limit together). Returns false, and takes nothing,
 * when the day's units are used up. Always true when the limit is unset.
 */
export async function consumeDaily(
  tenantId: string,
  name: LimitName,
  at: Date,
): Promise<boolean> {
  const limit = await getOrgLimit(tenantId, name);
  if (limit === null) return true;
  const rows = await withTenant({ tenantId }, (tx) =>
    tx
      .insert(limitCounter)
      .values({ tenantId, name, period: dateOf(at), used: 1 })
      .onConflictDoUpdate({
        target: [limitCounter.tenantId, limitCounter.name, limitCounter.period],
        set: { used: sql`${limitCounter.used} + 1` },
        setWhere: sql`${limitCounter.used} < ${limit}`,
      })
      .returning({ used: limitCounter.used }),
  );
  return rows.length > 0;
}
