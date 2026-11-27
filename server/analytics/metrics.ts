/**
 * Usage analytics (M07 T6): M3, M4, M5 and M8 of an environment, as numerator and denominator
 * (P8), from the SQL views of migration 0021 (derived tables only). A metric whose signals
 * (S1-S11, `environment_signal`) are missing is `unavailable`, never 0. Pure function of the
 * database: no state, the caller opens the tenant transaction (`withTenant`, with the project).
 */
import { and, eq, sql } from "drizzle-orm";
import {
  METRIC_CATALOG,
  METRIC_IDS,
  missingSignalsReason,
  missingSignalsUnlockedBy,
  NO_RETRIEVAL_REASON,
  type EnvironmentMetrics,
  type MetricId,
  type MetricResult,
  type MetricsQuery,
  type Unavailable,
} from "#shared/metrics";
import { c6Unavailable } from "#shared/lineage";
import { SIGNAL_CATALOG, type SignalId } from "#shared/capabilities";
import { c6Aggregate, type C6Aggregate } from "./lineage";
import { environmentSignal } from "../db/schema";
import { inChain, sliceFilters } from "./slice";
import { metricTurn } from "./views";
import type { LedgerContext } from "../ledger";
import { MemoKey } from "../utils/tx-memo";
import type { TenantTx } from "../utils/tenant";

interface Sum {
  numerator: number;
  denominator: number;
}

/** The metrics read from `metric_turn`; C6 has its own path (`c6Aggregate`). */
const VIEW_METRIC_IDS = METRIC_IDS.filter((id) => id !== "C6");

/** Sums per metric id (and `M8_UNLINKED`) over the turns that match the filters. */
async function sums(
  tx: TenantTx,
  chain: LedgerContext,
  query: MetricsQuery,
): Promise<Map<string, Sum>> {
  const result = new Map<string, Sum>();
  const view = metricTurn;
  const filters = sliceFilters(view, chain, query);
  // One plain aggregate with FILTER (no GROUP BY): no sort of the per-turn rows.
  const picks = [...VIEW_METRIC_IDS, "M8_UNLINKED"] as const;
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

/** Why a metric has nothing to count: the filters when any is set, else the metric's own reason. */
function emptyReasonOf(
  spec: (typeof METRIC_CATALOG)[MetricId],
  query: MetricsQuery,
): string {
  const filtered =
    query.from !== undefined ||
    query.to !== undefined ||
    query.agent !== undefined;
  return filtered
    ? "Nothing to count for these filters"
    : (spec.emptyReason ?? "Nothing to count yet");
}

/** The result of a metric that cannot be computed: no figures, never 0. */
function unavailableResult(
  base: Pick<MetricResult, "id" | "label" | "unit" | "definition">,
  why: Unavailable,
  coverage: MetricResult["coverage"] = null,
): MetricResult {
  return {
    ...base,
    status: "unavailable",
    numerator: null,
    denominator: null,
    ratio: null,
    reason: why.reason,
    unlockedBy: why.unlockedBy,
    coverage,
  };
}

/**
 * C6: stale items over the items whose source state is known. `partial` when some items are
 * unknown or ambiguous (they are in `coverage`, never in the figures); `unavailable` when none is
 * known.
 */
async function c6Result(
  tx: TenantTx,
  chain: LedgerContext,
  query: MetricsQuery,
  base: Pick<MetricResult, "id" | "label" | "unit" | "definition">,
  given?: C6Aggregate,
): Promise<MetricResult> {
  const { stale, current, coverage } =
    given ?? (await c6Aggregate(tx, chain, query));
  const why = c6Unavailable(coverage);
  if (why !== null) return unavailableResult(base, why, coverage);
  const denominator = stale + current;
  const left = coverage.total - coverage.known;
  const top = coverage.unknown[0];
  return {
    ...base,
    status: left === 0 ? "available" : "partial",
    numerator: stale,
    denominator,
    ratio: stale / denominator,
    reason:
      left === 0
        ? null
        : `C6 is known for ${coverage.known} of ${coverage.total} items (${coverage.unknown.reduce((n, u) => n + u.count, 0)} unknown, ${coverage.ambiguous} ambiguous)`,
    unlockedBy: top?.unlockedBy ?? null,
    coverage,
  };
}

/**
 * M3, M4, M5 and M8 (with its two companions) and C6 of the environment `chain`, filtered by the
 * event time of the turn (`from` inclusive, `to` exclusive) and by agent. Reads in one snapshot
 * when the caller's transaction is a snapshot.
 */
export async function environmentMetrics(
  tx: TenantTx,
  chain: LedgerContext,
  query: MetricsQuery,
  /** C6 of the same slice when the caller already has it (it is not read again). */
  c6?: C6Aggregate,
): Promise<EnvironmentMetrics> {
  const present = await presentSignals(tx, chain);
  const hasRetrieval = await anyRetrievalCall(tx, chain);
  const totals = await sums(tx, chain, query);
  const metrics: MetricResult[] = [];
  for (const id of METRIC_IDS) {
    const spec = METRIC_CATALOG[id];
    const base = {
      id,
      label: spec.label,
      unit: spec.unit,
      definition: spec.definition,
    };
    const why = unavailableWhy(spec, present, hasRetrieval);
    if (why !== null) {
      metrics.push(unavailableResult(base, why));
      continue;
    }
    if (id === "C6") {
      metrics.push(await c6Result(tx, chain, query, base, c6));
      continue;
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
    metrics.push({
      ...base,
      status: "available",
      numerator,
      denominator,
      ratio: denominator === 0 ? null : numerator / denominator,
      reason: denominator === 0 ? emptyReasonOf(spec, query) : null,
      unlockedBy: null,
      coverage: null,
    });
  }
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

const signalsMemo = new MemoKey<SignalId[]>();
const retrievalMemo = new MemoKey<boolean>();

/**
 * The signals (S1-S11) present in the environment. Read once per transaction (the many helpers
 * of a request ask for it); each call gets its own set.
 */
export async function presentSignals(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<Set<SignalId>> {
  const signals = await signalsMemo.run(tx, chain.environmentId, async () =>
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
  return new Set(signals);
}

/**
 * Every signal row of the environment `chain` (first and last seen, coverage), the input of
 * `buildCapabilities`.
 */
export function signalRows(tx: TenantTx, chain: LedgerContext) {
  return tx
    .select({
      signal: environmentSignal.signal,
      firstSeen: environmentSignal.firstSeen,
      lastSeen: environmentSignal.lastSeen,
      num: environmentSignal.coverageNum,
      den: environmentSignal.coverageDen,
    })
    .from(environmentSignal)
    .where(and(...inChain(environmentSignal, chain)));
}

/** True when the environment has at least one retrieval call (any time, any agent). */
export function anyRetrievalCall(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<boolean> {
  return retrievalMemo.run(tx, chain.environmentId, async () => {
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
  });
}

/**
 * Why a metric or omission kind is unavailable and what unlocks it: missing signals first, else no
 * retrieval call when it needs one; null when it is available.
 */
export function unavailableWhy(
  spec: { requires: readonly SignalId[]; needsRetrieval?: true },
  present: ReadonlySet<SignalId>,
  hasRetrieval: boolean,
): Unavailable | null {
  const missing = spec.requires.filter((s) => !present.has(s));
  if (missing.length > 0) {
    return {
      reason: missingSignalsReason(missing),
      unlockedBy: missingSignalsUnlockedBy(missing),
    };
  }
  return spec.needsRetrieval === true && !hasRetrieval
    ? {
        reason: NO_RETRIEVAL_REASON,
        unlockedBy: SIGNAL_CATALOG.S4.unlockedBy,
      }
    : null;
}

/** The reason text of `unavailableWhy`; null when it is available. */
export function unavailableReason(
  spec: { requires: readonly SignalId[]; needsRetrieval?: true },
  present: ReadonlySet<SignalId>,
  hasRetrieval: boolean,
): string | null {
  return unavailableWhy(spec, present, hasRetrieval)?.reason ?? null;
}
