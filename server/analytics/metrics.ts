/**
 * Usage analytics (M07 T6): M3, M4, M5 and M8 of an environment, as numerator and denominator
 * (P8), from the SQL views of migration 0020 (derived tables only). A metric whose signals
 * (S1-S11, `environment_signal`) are missing is `unavailable`, never 0. Pure function of the
 * database: no state, the caller opens the tenant transaction (`withTenant`, with the project).
 */
import { and, eq, gte, lt, sql, type SQL } from "drizzle-orm";
import {
  METRIC_CATALOG,
  METRIC_IDS,
  missingSignalsReason,
  type EnvironmentMetrics,
  type MetricId,
  type MetricResult,
  type MetricsQuery,
} from "#shared/metrics";
import type { SignalId } from "#shared/capabilities";
import { environmentSignal, metricTurn } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";

/** Numerator and denominator per metric id, summed over the turns that match the filters. */
async function sums(
  tx: TenantTx,
  chain: LedgerContext,
  query: MetricsQuery,
): Promise<Map<MetricId, { numerator: number; denominator: number }>> {
  const result = new Map<
    MetricId,
    { numerator: number; denominator: number }
  >();
  const view = metricTurn;
  const filters: SQL[] = [
    eq(view.tenantId, chain.tenantId),
    eq(view.projectId, chain.projectId),
    eq(view.environmentId, chain.environmentId),
  ];
  if (query.from !== undefined)
    filters.push(gte(view.occurredAt, new Date(query.from)));
  if (query.to !== undefined)
    filters.push(lt(view.occurredAt, new Date(query.to)));
  if (query.agent !== undefined) filters.push(eq(view.agentId, query.agent));
  const rows = await tx
    .select({
      metric: view.metric,
      numerator: sql<number>`coalesce(sum(${view.numerator}), 0)::float8`,
      denominator: sql<number>`coalesce(sum(${view.denominator}), 0)::float8`,
    })
    .from(view)
    .where(and(...filters))
    .groupBy(view.metric);
  for (const row of rows) {
    const id = METRIC_IDS.find((m) => m === row.metric);
    if (id !== undefined)
      result.set(id, {
        numerator: row.numerator,
        denominator: row.denominator,
      });
  }
  return result;
}

/**
 * M3, M4, M5 and M8 (with its two companions) of the environment `chain`, filtered by the event
 * time of the turn (`from` inclusive, `to` exclusive) and by agent. Reads in one snapshot when the
 * caller's transaction is a snapshot.
 */
export async function environmentMetrics(
  tx: TenantTx,
  chain: LedgerContext,
  query: MetricsQuery,
): Promise<EnvironmentMetrics> {
  const present = new Set<SignalId>(
    (
      await tx
        .select({ signal: environmentSignal.signal })
        .from(environmentSignal)
        .where(
          and(
            eq(environmentSignal.tenantId, chain.tenantId),
            eq(environmentSignal.projectId, chain.projectId),
            eq(environmentSignal.environmentId, chain.environmentId),
          ),
        )
    ).map((r) => r.signal),
  );
  const totals = await sums(tx, chain, query);
  const metrics = METRIC_IDS.map((id): MetricResult => {
    const spec = METRIC_CATALOG[id];
    const base = {
      id,
      label: spec.label,
      unit: spec.unit,
      definition: spec.definition,
    };
    const missing = spec.requires.filter((s) => !present.has(s));
    if (missing.length > 0) {
      return {
        ...base,
        status: "unavailable",
        numerator: null,
        denominator: null,
        ratio: null,
        reason: missingSignalsReason(missing),
      };
    }
    const { numerator, denominator } = totals.get(id) ?? {
      numerator: 0,
      denominator: 0,
    };
    return {
      ...base,
      status: "available",
      numerator,
      denominator,
      ratio: denominator === 0 ? null : numerator / denominator,
      reason: denominator === 0 ? "Nothing to count for these filters" : null,
    };
  });
  return {
    environmentId: chain.environmentId,
    range: { from: query.from ?? null, to: query.to ?? null },
    agentId: query.agent ?? null,
    metrics,
  };
}
