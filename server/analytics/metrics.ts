/**
 * Usage analytics (M07 T6): M3, M4, M5 and M8 of an environment, as numerator and denominator
 * (P8), from the SQL views of migration 0021 (derived tables only). A metric whose signals
 * (S1-S11, `environment_signal`) are missing is `unavailable`, never 0. Pure function of the
 * database: no state, the caller opens the tenant transaction (`withTenant`, with the project).
 */
import { and, eq, gte, lt, sql, type SQL } from "drizzle-orm";
import {
  METRIC_CATALOG,
  METRIC_IDS,
  missingSignalsReason,
  NO_RETRIEVAL_REASON,
  type EnvironmentMetrics,
  type MetricResult,
  type MetricsQuery,
} from "#shared/metrics";
import type { SignalId } from "#shared/capabilities";
import { environmentSignal } from "../db/schema";
import { metricTurn } from "./views";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";

interface Sum {
  numerator: number;
  denominator: number;
}

/** Sums per metric id (and `M8_UNLINKED`) over the turns that match the filters. */
async function sums(
  tx: TenantTx,
  chain: LedgerContext,
  query: MetricsQuery,
): Promise<Map<string, Sum>> {
  const result = new Map<string, Sum>();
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
  // One plain aggregate with FILTER (no GROUP BY): no sort of the per-turn rows.
  const picks = [...METRIC_IDS, "M8_UNLINKED"] as const;
  const columns = Object.fromEntries(
    picks.flatMap((id) => [
      [
        `${id}_n`,
        sql<number>`coalesce(sum(${view.numerator}) filter (where ${view.metric} = ${id}), 0)::float8`,
      ],
      [
        `${id}_d`,
        sql<number>`coalesce(sum(${view.denominator}) filter (where ${view.metric} = ${id}), 0)::float8`,
      ],
    ]),
  );
  const [row] = await tx
    .select(columns)
    .from(view)
    .where(and(...filters));
  for (const id of picks) {
    result.set(id, {
      numerator: Number(row?.[`${id}_n`] ?? 0),
      denominator: Number(row?.[`${id}_d`] ?? 0),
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
  const hasRetrieval = await anyRetrievalCall(tx, chain);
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
    const reason = unavailableReason(
      missing,
      spec.needsRetrieval === true && !hasRetrieval,
    );
    if (reason !== null) {
      return {
        ...base,
        status: "unavailable",
        numerator: null,
        denominator: null,
        ratio: null,
        reason,
      };
    }
    const { numerator, denominator } = totals.get(id) ?? {
      numerator: 0,
      denominator: 0,
    };
    if (numerator > denominator) {
      throw new Error(
        `metric ${id}: numerator ${numerator} above denominator ${denominator}`,
      );
    }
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
    unlinkedAssessments:
      metrics.find((m) => m.id === "M8")?.status === "available"
        ? (totals.get("M8_UNLINKED") ?? { numerator: 0, denominator: 0 })
        : null,
  };
}

/** True when the environment has at least one retrieval call (any time, any agent). */
async function anyRetrievalCall(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<boolean> {
  const rows = await tx
    .select({ turnId: metricTurn.turnId })
    .from(metricTurn)
    .where(
      and(
        eq(metricTurn.tenantId, chain.tenantId),
        eq(metricTurn.projectId, chain.projectId),
        eq(metricTurn.environmentId, chain.environmentId),
        eq(metricTurn.metric, "M3"),
      ),
    )
    .limit(1);
  return rows.length > 0;
}

/** Why a metric is unavailable: missing signals first, else no retrieval call; null when it is available. */
function unavailableReason(
  missing: readonly SignalId[],
  noRetrieval: boolean,
): string | null {
  if (missing.length > 0) return missingSignalsReason(missing);
  return noRetrieval ? NO_RETRIEVAL_REASON : null;
}
