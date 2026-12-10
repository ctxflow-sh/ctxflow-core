/**
 * Environment analytics (M07 T6): M3, M4 and M5 of an environment, as numerator and denominator
 * (P8), from `span` and its child tables (SQL over the window turn set of `turn-sql.ts`; C6 from
 * `lineage.ts`). A metric whose signals
 * (S1-S11, `environment_signal`) are missing is `unavailable`, never 0. Pure function of the
 * database: no state, the caller opens the tenant transaction (`withTenant`, with the project).
 */
import { and, sql } from "drizzle-orm";
import { z } from "zod";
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
import { inChain } from "./slice";
import { agentFilter, windowTurnCtes, withoutNestedLoops } from "./turn-sql";
import type { LedgerContext } from "../ledger";
import { MemoKey } from "../utils/tx-memo";
import type { TenantTx } from "../utils/tenant";

interface Sum {
  numerator: number;
  denominator: number;
}

/** Row of the one statement that sums M3, M4 and M5. */
const sumsRow = z.object({
  m3_n: z.coerce.number(),
  m3_d: z.coerce.number(),
  m4_n: z.coerce.number(),
  m4_d: z.coerce.number(),
  m5_n: z.coerce.number(),
  m5_d: z.coerce.number(),
});

/**
 * Sums of M3, M4 and M5 over the turns of the slice, from `span` (see `windowTurnCtes` for the
 * turn definition and its two bounded differences). M3 counts retrieval calls (a client and
 * server pair once) with an identified item; M4 counts server-seen tool calls whose turn names a
 * conversation and a user on its activity spans; M5 counts agent turns with no remote client call
 * lacking a server twin and no unverifiable item.
 */
async function sums(
  tx: TenantTx,
  chain: LedgerContext,
  query: MetricsQuery,
): Promise<Map<string, Sum>> {
  const result = new Map<string, Sum>();
  const rows = await withoutNestedLoops(tx, () =>
    tx.execute(sql`
    with ${windowTurnCtes(chain, query)},
    m3 as (
      select bool_or(exists (select 1 from span_document d where d.span_id = c.id and d.identified)) as has_items
      from calls c where true${agentFilter("c", query)}
      group by c.trace_id, c.turn_span, c.lkey having bool_or(c.kind = 'retrieval')),
    m4 as (
      select bool_or(t.has_conversation and t.has_user) as linked
      from calls c join tstat t on t.trace_id = c.trace_id and t.turn_span is not distinct from c.turn_span
      where true${agentFilter("c", query)}
      group by c.trace_id, c.turn_span, c.lkey having bool_or(c.side = 'server') and bool_or(c.is_tool)),
    -- Turns with an item that cannot be verified: found once from the calls, then joined.
    unverified as (
      select distinct c.trace_id, c.turn_span
      from calls c join span_document d on d.span_id = c.id
      where c.turn_span is not null and not d.verifiable),
    m5 as (
      select (not t.has_unlinked and u.trace_id is null) as ok
      from tstat t left join unverified u on u.trace_id = t.trace_id and u.turn_span = t.turn_span
      where not t.trace_turn${agentFilter("t", query)})
    select (select count(*) filter (where has_items) from m3) as m3_n, (select count(*) from m3) as m3_d,
           (select count(*) filter (where linked) from m4) as m4_n, (select count(*) from m4) as m4_d,
           (select count(*) filter (where ok) from m5) as m5_n, (select count(*) from m5) as m5_d`),
  );
  const row = sumsRow.parse(rows[0]);
  result.set("M3", { numerator: row.m3_n, denominator: row.m3_d });
  result.set("M4", { numerator: row.m4_n, denominator: row.m4_d });
  result.set("M5", { numerator: row.m5_n, denominator: row.m5_d });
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
    status: left === 0 && !coverage.truncated ? "available" : "partial",
    numerator: stale,
    denominator,
    ratio: stale / denominator,
    reason:
      [
        left === 0
          ? null
          : `C6 is known for ${coverage.known} of ${coverage.total} items (${coverage.unknown.reduce((n, u) => n + u.count, 0)} unknown, ${coverage.ambiguous} ambiguous)`,
        coverage.truncated
          ? `The range holds more retrieved items than C6 evaluates: only the newest ${coverage.total} are counted`
          : null,
      ]
        .filter((x) => x !== null)
        .join(". ") || null,
    unlockedBy: top?.unlockedBy ?? null,
    coverage,
  };
}

/**
 * M3, M4, M5 and C6 of the environment `chain`, filtered by the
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
  };
}

const signalsMemo = new MemoKey<SignalId[]>();
const retrievalMemo = new MemoKey<boolean>();

/**
 * The one place where the analytics read the derived `environment_signal` table: every signal row
 * of the environment (first and last seen, coverage). The signals and capabilities task replaces
 * this function with a read of `span`; nothing else in this file or in the readers of omissions,
 * health and lineage touches that table.
 */
function readSignalRows(tx: TenantTx, chain: LedgerContext) {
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

/**
 * The signals (S1-S11) present in the environment. Read once per transaction (the many helpers
 * of a request ask for it); each call gets its own set.
 */
export async function presentSignals(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<Set<SignalId>> {
  const signals = await signalsMemo.run(tx, chain.environmentId, async () =>
    (await readSignalRows(tx, chain)).map((r) => r.signal),
  );
  return new Set(signals);
}

/** Every signal row of the environment `chain`, the input of `buildCapabilities`. */
export function signalRows(tx: TenantTx, chain: LedgerContext) {
  return readSignalRows(tx, chain);
}

/** True when the environment has at least one retrieval call (any time, any agent): a probe of index I1. */
export function anyRetrievalCall(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<boolean> {
  return retrievalMemo.run(tx, chain.environmentId, async () => {
    const rows = await tx.execute(sql`
      select 1 from span where tenant_id = ${chain.tenantId} and project_id = ${chain.projectId}
        and environment_id = ${chain.environmentId} and tool_kind = 'retrieval' limit 1`);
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
