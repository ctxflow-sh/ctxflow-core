import { and, eq, gte, lt, sql } from "drizzle-orm";
import {
  nextUtcMonthStart,
  utcMonthStart,
  type LimitName,
} from "#shared/limits";
import { limitCounter, usageCounter } from "../db/schema";
import type { Entitlements } from "../entitlements/resolve";
import type { LedgerContext } from "../ledger";
import { dbOf, type TenantTx, type Tx } from "../utils/tenant";
import { dateOf } from "./limits.rules";

/**
 * Usage counters and the locks that serialize writers by limit. Kept apart from the service (which
 * reads the effective limits, so it pulls the entitlements and the license), so that the ledger
 * append, and every tool that imports `countSpans` such as `pnpm span:rebuild`, does not.
 */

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

/** Spans an organization ingested in the UTC month of `at` (sum of its environment counters). */
export async function sumMonthSpans(
  uow: Tx,
  tenantId: string,
  at: Date,
): Promise<number> {
  const [row] = await dbOf(uow)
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
}

/** Units of the named per-day limit already used by an organization on the UTC day of `at`. */
export async function usedOnDay(
  uow: Tx,
  tenantId: string,
  name: LimitName,
  at: Date,
): Promise<number> {
  const [row] = await dbOf(uow)
    .select({ used: limitCounter.used })
    .from(limitCounter)
    .where(
      and(
        eq(limitCounter.tenantId, tenantId),
        eq(limitCounter.name, name),
        eq(limitCounter.period, dateOf(at)),
      ),
    );
  return row?.used ?? 0;
}

/**
 * Takes one unit of the named per-day limit of an organization, atomically (one conditional
 * upsert: concurrent callers cannot pass `limit` together). False, and nothing taken, when the
 * day's units are used up.
 */
export async function takeDailyUnit(
  uow: Tx,
  tenantId: string,
  name: LimitName,
  at: Date,
  limit: number,
): Promise<boolean> {
  const rows = await dbOf(uow)
    .insert(limitCounter)
    .values({ tenantId, name, period: dateOf(at), used: 1 })
    .onConflictDoUpdate({
      target: [limitCounter.tenantId, limitCounter.name, limitCounter.period],
      set: { used: sql`${limitCounter.used} + 1` },
      setWhere: sql`${limitCounter.used} < ${limit}`,
    })
    .returning({ used: limitCounter.used });
  return rows.length > 0;
}
