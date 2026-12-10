/**
 * Health of an environment (UX pass, phase 3, B1): the four tiles, the secondary figures, the
 * "Needs attention" rows and what is not measured, in one snapshot. It reuses the readers of the
 * metrics, the omissions and the data views, so every figure has the same rules as the view it
 * links to. A figure whose signals are missing is `unavailable` with the reason, never 0. Pure
 * function of the database: the caller opens the tenant transaction (`withEnvironment`).
 */
import { sourceTitles } from "./display-facts";
import { sql } from "drizzle-orm";
import { z } from "zod";
import { UNNAMED_TOOL, type AgentRef } from "#shared/agent-read";
import {
  SIGNAL_CATALOG,
  noIgnoredAttributes,
  type EnvironmentCapabilities,
  type SignalId,
} from "#shared/capabilities";
import {
  DATA_VIEW_CATALOG,
  available,
  mapFigure,
  partial,
  ratioOf,
  unavailable,
  type Figure,
  type LagStats,
  type Ratio,
} from "#shared/data-views";
import { signalGuidePath } from "#shared/docs";
import {
  HEALTH_FIGURE_LABEL,
  HEALTH_TILES,
  MAX_ATTENTION,
  TURNS_SPARK_DAYS,
  type AttentionItem,
  type DeliveredSummary,
  type HealthFigureId,
  type FreshnessTrend,
  type HealthQuery,
  type HealthSummary,
  type HealthTileId,
  type NotMeasured,
} from "#shared/health";
import {
  METRIC_CATALOG,
  type MetricId,
  type MetricResult,
} from "#shared/metrics";
import { lastEventBySide } from "#shared/environment-status";
import { OMISSION_CATALOG } from "#shared/omissions";
import { buildCapabilities } from "#shared/signal-capabilities";
import { turnRefOf } from "./refs";
import { activityPredicate } from "../trace/sql";
import type { LedgerContext } from "../ledger";
import { canReadKeys } from "../utils/environment-status";
import type { TenantContext } from "../utils/require-permission";
import type { TenantTx } from "../utils/tenant";
import { indexHealth, sourceFreshness } from "./data-views";
import { readNeverRetrieved } from "./data-views-retrieval";
import { readDelivered } from "./delivered";
import { healthData, seriesDays } from "./health-data";
import { c6Aggregate, type C6Aggregate } from "./lineage";
import {
  anyRetrievalCall,
  environmentMetrics,
  presentSignals,
  signalRows,
  unavailableWhy,
} from "./metrics";
import { agentRefOf } from "./slice";
import {
  NO_RETRIEVAL_ROW,
  windowTurnCtes,
  withoutNestedLoops,
} from "./turn-sql";

const DAY_MS = 86_400_000;

/** Signals each figure needs: the first missing one that this version collects is its unlock. */
const FIGURE_REQUIRES: Record<HealthFigureId, readonly SignalId[]> = {
  stale: METRIC_CATALOG.C6.requires,
  "missing-retrieval": OMISSION_CATALOG.no_retrieval.requires,
  "never-retrieved": DATA_VIEW_CATALOG["never-retrieved"].requires,
  "failed-tools": OMISSION_CATALOG.tool_failed.requires,
  "failed-retrievals": OMISSION_CATALOG.retrieval_failed.requires,
  "context-delivered": DATA_VIEW_CATALOG.delivered.requires,
  "index-lag": DATA_VIEW_CATALOG["index-health"].requires,
};

/** Every figure that can be "not measured", in display order. */
const FIGURE_IDS: readonly HealthFigureId[] = [
  ...HEALTH_TILES,
  "failed-retrievals",
  "context-delivered",
  "index-lag",
];

/** A ratio figure from a numerator and a denominator; nothing to count is `unavailable`, not 0 %. */
function ratioFigure(
  numerator: number,
  denominator: number,
  empty: string,
): Figure<Ratio> {
  return denominator > 0
    ? available(ratioOf(numerator, denominator))
    : unavailable(empty, null);
}

/** A metric of `environmentMetrics` as a ratio figure (its status, reason and unlock kept). */
function metricFigure(
  metrics: readonly MetricResult[],
  id: MetricId,
): Figure<Ratio> {
  const m = metrics.find((r) => r.id === id);
  if (m === undefined) throw new Error(`metric ${id} missing`);
  if (
    m.status === "unavailable" ||
    m.numerator === null ||
    m.denominator === null ||
    m.denominator === 0
  )
    return unavailable(
      m.reason ?? "Nothing to count in this range",
      m.status === "unavailable" ? m.unlockedBy : null,
    );
  const value = ratioOf(m.numerator, m.denominator);
  return m.status === "partial"
    ? partial(value, m.reason ?? "Partly known", m.unlockedBy)
    : available(value);
}

const turnsRow = z.object({
  n: z.coerce.number(),
});
const dayRow = z.object({ day: z.string(), n: z.coerce.number() });
const lastRow = z.object({ at: z.string().nullable() });

/**
 * Turns in the range, and per UTC day for the sparkline (ending at `to`, else at the newest turn).
 * Turns are those of `windowTurnCtes` (step turns are not counted); the range bounds the time the
 * spans were received, the days are the start of the turn.
 */
async function turnsOf(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<{
  total: number;
  byDay: HealthSummary["turnsByDay"];
  lastTurnAt: Date | null;
}> {
  const [totalRow] = await withoutNestedLoops(tx, () =>
    tx.execute(
      sql`with ${windowTurnCtes(chain, query)} select count(*) as n from turns`,
    ),
  );
  const total = turnsRow.parse(totalRow).n;
  // The newest activity span of the environment: one probe of index I1 in descending order.
  const [lastSpan] = await tx.execute(sql`
    select s.started_at::text as at from span s
    where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
      and s.environment_id = ${chain.environmentId} and ${activityPredicate}
    order by s.received_at desc limit 1`);
  const last = lastRow.parse(lastSpan ?? { at: null }).at;
  const lastTurnAt = last === null ? null : new Date(last);
  // The sparkline ends at `to`; with only `from` (a preset), today; with no range, the newest turn.
  let end = lastTurnAt ?? new Date();
  if (query.to !== undefined) end = new Date(Date.parse(query.to) - 1);
  else if (query.from !== undefined) end = new Date();
  const lastDay = Date.UTC(
    end.getUTCFullYear(),
    end.getUTCMonth(),
    end.getUTCDate(),
  );
  const firstDay = lastDay - (TURNS_SPARK_DAYS - 1) * DAY_MS;
  const rows =
    total === 0
      ? []
      : await withoutNestedLoops(tx, () =>
          tx.execute(sql`
          with ${windowTurnCtes(chain, {
            from: new Date(firstDay).toISOString(),
            to: new Date(lastDay + DAY_MS).toISOString(),
          })}
          select to_char(t.started_at at time zone 'UTC', 'YYYY-MM-DD') as day, count(*) as n
          from turns t
          where t.started_at >= ${new Date(firstDay).toISOString()}::timestamptz
            and t.started_at < ${new Date(lastDay + DAY_MS).toISOString()}::timestamptz
          group by 1`),
        );
  const counts = new Map(
    rows.map((r) => dayRow.parse(r)).map((r) => [r.day, r.n]),
  );
  const byDay = Array.from({ length: TURNS_SPARK_DAYS }, (_, i) => {
    const key = new Date(firstDay + i * DAY_MS).toISOString().slice(0, 10);
    return { day: key, turns: counts.get(key) ?? 0 };
  });
  return { total, byDay, lastTurnAt };
}

/**
 * Logical calls in the range, a client and server pair counting once: the tool calls (see
 * `isToolCallSpan`) or, with `tool` false, the others (generic retrieval, rerank). Every call is in
 * one of the two.
 */
async function logicalCalls(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
  tool: boolean,
): Promise<number> {
  const [row] = await withoutNestedLoops(tx, () =>
    tx.execute(sql`
    with ${windowTurnCtes(chain, query)},
    g as (select bool_or(c.is_tool) as tool from calls c group by c.trace_id, c.turn_span, c.lkey)
    select count(*) as n from g where tool = ${tool}`),
  );
  return turnsRow.parse(row).n;
}

const agentCountRow = z.object({
  agent: z.string().nullable(),
  agent_name: z.string().nullable(),
  agent_service: z.string().nullable(),
  n: z.coerce.number(),
});

/** Turns without retrieval per agent (`no_retrieval` omissions), most first. */
async function noRetrievalByAgent(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<{ agent: AgentRef | null; turns: number }[]> {
  const rows = await withoutNestedLoops(tx, () =>
    tx.execute(sql`
    with ${windowTurnCtes(chain, query)}
    select t.agent, min(t.agent_name) as agent_name, min(t.agent_service) as agent_service, count(*) as n
    from tstat t where ${NO_RETRIEVAL_ROW} and not t.has_action group by t.agent`),
  );
  return rows
    .map((r) => agentCountRow.parse(r))
    .map((r) => ({
      agent:
        r.agent === null
          ? null
          : agentRefOf(r.agent, r.agent_service, r.agent_name),
      turns: r.n,
    }))
    .sort((a, b) => b.turns - a.turns);
}

const failedRow = z.object({
  tool: z.string(),
  calls: z.coerce.number(),
  trace_id: z.string(),
  span: z.string(),
  trace_turn: z.boolean(),
});

/** Failed logical calls per tool (`tool_failed` omissions), with the newest turn, most first. */
async function failedByTool(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<{ tool: string; calls: number; turnRef: string }[]> {
  // The name of a logical call: its tool-call row first, then its server row, as in the Tools view (`actions.ts`).
  const rows = await withoutNestedLoops(tx, () =>
    tx.execute(sql`
    with ${windowTurnCtes(chain, query)},
    failed as (
      select c.trace_id, t.ref_span, t.trace_turn, t.started_at,
             (array_agg(c.name order by (c.name = ${UNNAMED_TOOL}), c.is_tool desc, (c.side = 'server') desc, c.id))[1] as tool
      from calls c join tstat t on t.trace_id = c.trace_id and t.turn_span is not distinct from c.turn_span
      group by c.trace_id, c.turn_span, t.ref_span, t.trace_turn, t.started_at, c.lkey
      having bool_or(c.status = 'error') and bool_or(c.is_tool))
    select f.tool, count(*) as calls,
           (array_agg(f.trace_id order by f.started_at desc nulls last, f.trace_id))[1] as trace_id,
           (array_agg(f.ref_span order by f.started_at desc nulls last, f.trace_id))[1] as span,
           (array_agg(f.trace_turn order by f.started_at desc nulls last, f.trace_id))[1] as trace_turn
    from failed f group by f.tool`),
  );
  // The turn span of a trace turn is the trace's earliest parentless span, which need not be an
  // activity span: it is looked up for the one row of each tool, after the narrowing.
  const roots = new Map<string, string>();
  for (const r of rows.map((x) => failedRow.parse(x))) {
    if (!r.trace_turn) continue;
    const [root] = await tx.execute(sql`
      select s.span_id from span s
      where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
        and s.environment_id = ${chain.environmentId} and s.trace_id = ${r.trace_id}
      order by (s.parent_span_id is not null), s.started_at nulls last, s.span_id limit 1`);
    const id = z.object({ span_id: z.string() }).safeParse(root);
    if (id.success) roots.set(r.trace_id, id.data.span_id);
  }
  return rows
    .map((r) => failedRow.parse(r))
    .map((r) => ({
      tool: r.tool,
      calls: r.calls,
      turnRef: turnRefOf({
        traceId: r.trace_id,
        spanId: roots.get(r.trace_id) ?? r.span,
      }),
    }))
    .sort((a, b) => b.calls - a.calls || a.tool.localeCompare(b.tool));
}

/** Failed logical calls that are no tool call (`retrieval_failed` omissions) in the range. */
async function failedRetrievals(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<number> {
  const [row] = await withoutNestedLoops(tx, () =>
    tx.execute(sql`
    with ${windowTurnCtes(chain, query)},
    g as (select bool_or(c.is_tool) as tool from calls c group by c.trace_id, c.turn_span, c.lkey
          having bool_or(c.status = 'error'))
    select count(*) as n from g where not tool`),
  );
  return turnsRow.parse(row).n;
}

/** Signals active over the signals this version collects, and the stopped ones. */
async function capabilitiesOf(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<EnvironmentCapabilities> {
  return buildCapabilities(
    chain.environmentId,
    await signalRows(tx, chain),
    noIgnoredAttributes(),
    [],
  );
}

/** The figures that are unavailable for a signal this version collects, with that signal. */
function notMeasuredOf(
  figures: Record<HealthFigureId, Figure<unknown>>,
  present: ReadonlySet<SignalId>,
): NotMeasured[] {
  return FIGURE_IDS.flatMap((figure) => {
    if (figures[figure].status !== "unavailable") return [];
    const signal = FIGURE_REQUIRES[figure].find(
      (s) => !present.has(s) && SIGNAL_CATALOG[s].collected,
    );
    return signal === undefined
      ? []
      : [
          {
            figure,
            label: HEALTH_FIGURE_LABEL[figure],
            signal,
            docsPath: signalGuidePath(signal),
          },
        ];
  });
}

/**
 * Freshness of the context by turn: the turns of the range that got an item of a version already
 * replaced when it was read, over the turns with an item of known state, and per day. It reads the
 * `c6_slice` the stale tile already evaluated (one more pass over it), not the chain rule of 7-4:
 * that one walks the chain of one item at a time, so over a range it would cost a walk per item
 * for the same verdict (UC20: the two agree).
 */
function freshnessFigure(
  c6: C6Aggregate | undefined,
  stale: Figure<Ratio>,
  days: readonly string[],
): Figure<FreshnessTrend> {
  const counts = c6?.turnCounts ?? null;
  if (counts === null)
    return unavailable(
      stale.reason ?? "The freshness of the context is not measured here",
      stale.unlockedBy,
      stale.docsPath,
    );
  if (counts.known === 0)
    return unavailable(
      "No turn in this range received an item whose version could be compared with its source",
      stale.unlockedBy,
      stale.docsPath,
    );
  const byDay = new Map(counts.byDay.map((d) => [d.day, d]));
  return available({
    turns: ratioOf(counts.stale, counts.known),
    byDay: days.map((day) => {
      const d = byDay.get(day);
      return { day, known: d?.known ?? 0, stale: d?.stale ?? 0 };
    }),
  });
}

/** Tone rank of a row: red first, then amber rows by kind. */
const ATTENTION_RANK: Record<AttentionItem["kind"], number> = {
  failed_tool: 0,
  stale_document: 1,
  no_retrieval: 2,
  deleted_still_indexed: 3,
  stopped_signal: 4,
};

/** Health of the environment `chain` over `from` (inclusive) and `to` (exclusive). */
export async function environmentHealth(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
  ctx: Pick<TenantContext, "role">,
): Promise<HealthSummary> {
  const present = await presentSignals(tx, chain);
  const hasRetrieval = await anyRetrievalCall(tx, chain);
  const noRetrievalWhy = unavailableWhy(
    OMISSION_CATALOG.no_retrieval,
    present,
    hasRetrieval,
  );
  const failedWhy = unavailableWhy(
    OMISSION_CATALOG.tool_failed,
    present,
    hasRetrieval,
  );
  const retrievalFailedWhy = unavailableWhy(
    OMISSION_CATALOG.retrieval_failed,
    present,
    hasRetrieval,
  );
  const sourcesKnown = DATA_VIEW_CATALOG.sources.requires
    .concat(DATA_VIEW_CATALOG["index-health"].requires)
    .every((s) => present.has(s));

  // C6 is read once: the tile and the stale rows come from the same `c6_slice`.
  const c6 =
    unavailableWhy(METRIC_CATALOG.C6, present, hasRetrieval) === null
      ? c6Aggregate(tx, chain, query, {
          staleSources: MAX_ATTENTION,
          turnCounts: true,
        })
      : Promise.resolve(undefined);
  const [
    metrics,
    turns,
    calls,
    retrievalCalls,
    retrievalFailed,
    noRetrieval,
    failed,
    never,
    index,
    caps,
    sources,
    delivered,
    data,
  ] = await Promise.all([
    c6.then((given) => environmentMetrics(tx, chain, query, given)),
    turnsOf(tx, chain, query),
    failedWhy === null ? logicalCalls(tx, chain, query, true) : 0,
    retrievalFailedWhy === null ? logicalCalls(tx, chain, query, false) : 0,
    retrievalFailedWhy === null ? failedRetrievals(tx, chain, query) : 0,
    noRetrievalWhy === null ? noRetrievalByAgent(tx, chain, query) : [],
    failedWhy === null ? failedByTool(tx, chain, query) : [],
    readNeverRetrieved(tx, chain, { ...query, level: "documents", limit: 1 }),
    indexHealth(tx, chain, query),
    capabilitiesOf(tx, chain),
    sourcesKnown
      ? sourceFreshness(tx, chain, { ...query, limit: MAX_ATTENTION })
      : null,
    readDelivered(tx, chain, query),
    healthData(tx, chain, query, { canReadKeys: canReadKeys(ctx.role) }),
  ]);
  const stale = metricFigure(metrics.metrics, "C6");
  const c6Slice = await c6;
  const staleDocs = c6Slice?.staleSources ?? { rows: [], total: 0 };

  const noRetrievalTurns = noRetrieval.reduce((n, r) => n + r.turns, 0);
  const failedCalls = failed.reduce((n, r) => n + r.calls, 0);
  const tiles: Record<HealthTileId, Figure<Ratio>> = {
    stale,
    "missing-retrieval":
      noRetrievalWhy === null
        ? ratioFigure(noRetrievalTurns, turns.total, "No turns in this range")
        : unavailable(noRetrievalWhy.reason, noRetrievalWhy.unlockedBy),
    "never-retrieved": mapFigure(never.result, (v) => v.total),
    "failed-tools":
      failedWhy === null
        ? ratioFigure(failedCalls, calls, "No tool calls in this range")
        : unavailable(failedWhy.reason, failedWhy.unlockedBy),
  };
  const failedRetrievalsFigure: Figure<Ratio> =
    retrievalFailedWhy === null
      ? ratioFigure(
          retrievalFailed,
          retrievalCalls,
          "No generic retrieval or rerank calls were seen in this range",
        )
      : unavailable(retrievalFailedWhy.reason, retrievalFailedWhy.unlockedBy);
  const indexLag: Figure<Pick<LagStats, "medianS" | "p95S">> = mapFigure(
    index.lag,
    (v) => ({ medianS: v.medianS, p95S: v.p95S }),
  );
  const deliveredFigure = delivered.result;
  const contextDelivered: Figure<DeliveredSummary> =
    deliveredFigure.status !== "unavailable" &&
    deliveredFigure.value.perTurn === null
      ? unavailable("No turns in this range", null)
      : mapFigure(deliveredFigure, (v): DeliveredSummary => ({
          chunks: v.chunks,
          turns: v.turns,
          perTurn: v.perTurn ?? 0,
        }));

  const collected = caps.signals.filter((s) => s.collected);
  const titles = await sourceTitles(
    tx,
    chain,
    staleDocs.rows.map((d) => d.sourceId),
  );
  const attention: AttentionItem[] = [
    ...failed.map((f): AttentionItem => ({ kind: "failed_tool", ...f })),
    ...staleDocs.rows.map((d): AttentionItem => ({
      kind: "stale_document",
      documentRef: d.sourceId,
      sourceTitle: titles.get(d.sourceId) ?? null,
      deleted: d.deleted,
      turns: d.turns,
    })),
    ...noRetrieval.flatMap((r): AttentionItem[] =>
      r.agent === null
        ? []
        : [{ kind: "no_retrieval", agent: r.agent, turns: r.turns }],
    ),
    ...(sources?.items ?? []).flatMap((s): AttentionItem[] =>
      s.deletedStillIndexed.value === true && s.liveChunks.value !== null
        ? [
            {
              kind: "deleted_still_indexed",
              documentRef: s.sourceId,
              sourceTitle: s.sourceTitle,
              chunks: s.liveChunks.value,
            },
          ]
        : [],
    ),
    ...caps.signals.flatMap((s): AttentionItem[] =>
      s.state === "stopped" && s.stoppedDaysAgo !== null
        ? [
            {
              kind: "stopped_signal",
              signal: s.signal,
              name: s.name,
              daysAgo: s.stoppedDaysAgo,
            },
          ]
        : [],
    ),
  ].sort((a, b) => ATTENTION_RANK[a.kind] - ATTENTION_RANK[b.kind]);

  return {
    environmentId: chain.environmentId,
    range: { from: query.from ?? null, to: query.to ?? null },
    turns: turns.total,
    lastTurnAt: turns.lastTurnAt?.toISOString() ?? null,
    tiles,
    turnsByDay: turns.byDay,
    failedRetrievals: failedRetrievalsFigure,
    contextDelivered,
    indexLag,
    dataReceived: {
      active: collected.filter((s) => s.state === "active").length,
      collected: collected.length,
    },
    attention: attention.slice(0, MAX_ATTENTION),
    // Stale documents are read up to the cap: the ones past it are counted, not listed.
    moreAttention:
      Math.max(0, attention.length - MAX_ATTENTION) +
      (staleDocs.total - staleDocs.rows.length),
    notMeasured: notMeasuredOf(
      {
        ...tiles,
        "failed-retrievals": failedRetrievalsFigure,
        "context-delivered": contextDelivered,
        "index-lag": indexLag,
      },
      present,
    ),
    data: {
      ingest: { ...data.ingest, lastReceived: lastEventBySide(caps) },
      pipelines: data.pipelines,
      artifacts: data.artifacts,
      freshness: freshnessFigure(c6Slice, stale, seriesDays(query)),
    },
  };
}
