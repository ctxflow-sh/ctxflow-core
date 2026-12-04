/**
 * Health of an environment (UX pass, phase 3, B1): the four tiles, the secondary figures, the
 * "Needs attention" rows and what is not measured, in one snapshot. It reuses the readers of the
 * metrics, the omissions and the data views, so every figure has the same rules as the view it
 * links to. A figure whose signals are missing is `unavailable` with the reason, never 0. Pure
 * function of the database: the caller opens the tenant transaction (`withEnvironment`).
 */
import { sourceTitles } from "./display-facts";
import { and, count, eq, inArray, max, sql, type SQL } from "drizzle-orm";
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
import { agent, toolCall, turn } from "../db/schema";
import { requireTurnRef, turnRefs } from "./refs";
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
import {
  inChain,
  logicalCallKey,
  logicalToolCall,
  RETRIEVAL_SPAN_SQL,
  sliceFilters,
} from "./slice";
import { countedOmission } from "./omissions";
import { omission } from "./views";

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

/** Event time of a turn, the expression of the index `turn_occurred_idx`. */
const occurredAt = sql`coalesce(${turn.startedAt}, ${turn.endedAt}, ${turn.createdAt})`;

/** Turns at or after `at` (`op` `>=`) or before it (`<`); the time is sent as text, cast in SQL. */
function occurredBound(op: ">=" | "<", at: Date | string): SQL {
  const iso = new Date(at).toISOString();
  return op === ">="
    ? sql`${occurredAt} >= ${iso}::timestamptz`
    : sql`${occurredAt} < ${iso}::timestamptz`;
}

/** `from` inclusive and `to` exclusive on the event time of the turn. */
function turnRange(query: HealthQuery): SQL[] {
  return [
    ...(query.from === undefined ? [] : [occurredBound(">=", query.from)]),
    ...(query.to === undefined ? [] : [occurredBound("<", query.to)]),
  ];
}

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

/** Turns in the range, and per UTC day for the sparkline (ending at `to`, else at the newest turn). */
async function turnsOf(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<{
  total: number;
  byDay: HealthSummary["turnsByDay"];
  lastTurnAt: Date | null;
}> {
  const range = turnRange(query);
  const where = [...inChain(turn, chain), ...range];
  const inRange = range.length === 0 ? sql`true` : and(...range);
  // One scan of the environment's turns: the count in the range and the newest of all time.
  const [row] = await tx
    .select({
      n: sql`count(*) filter (where ${inRange})`.mapWith(Number),
      newest: sql`max(${occurredAt}) filter (where ${inRange})`.mapWith(
        turn.startedAt,
      ),
      last: sql`max(${occurredAt})`.mapWith(turn.startedAt),
    })
    .from(turn)
    .where(and(...inChain(turn, chain)));
  const total = row?.n ?? 0;
  // The sparkline ends at `to`; with only `from` (a preset), today; with no range, the newest turn.
  let end = row?.newest ?? new Date();
  if (query.to !== undefined) end = new Date(Date.parse(query.to) - 1);
  else if (query.from !== undefined) end = new Date();
  const lastDay = Date.UTC(
    end.getUTCFullYear(),
    end.getUTCMonth(),
    end.getUTCDate(),
  );
  const firstDay = lastDay - (TURNS_SPARK_DAYS - 1) * DAY_MS;
  const day = sql<string>`to_char(${occurredAt} at time zone 'UTC', 'YYYY-MM-DD')`;
  const rows =
    total === 0
      ? []
      : await tx
          .select({ day, n: count() })
          .from(turn)
          .where(
            and(
              ...where,
              occurredBound(">=", new Date(firstDay)),
              occurredBound("<", new Date(lastDay + DAY_MS)),
            ),
          )
          .groupBy(day);
  const counts = new Map(rows.map((r) => [r.day, r.n]));
  const byDay = Array.from({ length: TURNS_SPARK_DAYS }, (_, i) => {
    const key = new Date(firstDay + i * DAY_MS).toISOString().slice(0, 10);
    return { day: key, turns: counts.get(key) ?? 0 };
  });
  return { total, byDay, lastTurnAt: row?.last ?? null };
}

/**
 * Logical calls in the range, a client and server pair counting once: the tool calls (see
 * `isToolCall`) or, with `tool` false, the others (generic retrieval, rerank). Every call is in
 * one of the two.
 */
async function logicalCalls(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
  tool: boolean,
): Promise<number> {
  const calls = tx
    .select({ one: sql`1`.as("one") })
    .from(toolCall)
    .innerJoin(turn, eq(turn.id, toolCall.turnId))
    .where(and(...inChain(toolCall, chain), ...turnRange(query)))
    .groupBy(toolCall.turnId, logicalCallKey)
    .having(tool ? logicalToolCall : sql`not ${logicalToolCall}`)
    .as("calls");
  const [row] = await tx.select({ n: count() }).from(calls);
  return row?.n ?? 0;
}

/** Turns without retrieval per agent (`no_retrieval` omissions), most first. */
async function noRetrievalByAgent(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<{ agent: AgentRef | null; turns: number }[]> {
  const rows = await tx
    .select({ agentId: omission.agentId, n: count() })
    .from(omission)
    .where(
      and(
        ...sliceFilters(omission, chain, query),
        eq(omission.kind, "no_retrieval"),
        countedOmission,
      ),
    )
    .groupBy(omission.agentId);
  const ids = rows.flatMap((r) => (r.agentId === null ? [] : [r.agentId]));
  const agents =
    ids.length === 0
      ? []
      : await tx
          .select({
            id: agent.id,
            serviceName: agent.serviceName,
            name: agent.name,
          })
          .from(agent)
          .where(and(...inChain(agent, chain), inArray(agent.id, ids)));
  const byId = new Map(agents.map((a) => [a.id, a]));
  return rows
    .map((r) => ({
      agent: r.agentId === null ? null : (byId.get(r.agentId) ?? null),
      turns: r.n,
    }))
    .sort((a, b) => b.turns - a.turns);
}

/** Failed logical calls per tool (`tool_failed` omissions), with the newest turn, most first. */
async function failedByTool(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<{ tool: string; calls: number; turnId: number; turnRef: string }[]> {
  // The name of a logical call: its tool-call row first, then its server row, as in the Tools view (`actions.ts`).
  const tool = sql<string>`(select c.tool_name from ${toolCall} c where c.id = any(${omission.toolCallIds}) order by (c.tool_name = ${UNNAMED_TOOL}), (coalesce(c.kind, 'tool') = 'tool' or (c.kind = 'retrieval' and c.tool_name <> ${RETRIEVAL_SPAN_SQL})) desc, (c.side = 'server') desc, c.id limit 1)`;
  const rows = await tx
    .select({
      tool,
      calls: count(),
      turnId: max(omission.turnId),
    })
    .from(omission)
    .where(
      and(
        ...sliceFilters(omission, chain, query),
        eq(omission.kind, "tool_failed"),
        sql`${tool} is not null`,
      ),
    )
    // Group by the first select column: repeating the parametrized sub-select makes Postgres reject the grouping (42803).
    .groupBy(sql`1`);
  const refs = await turnRefs(
    tx,
    chain,
    rows.flatMap((r) => (r.turnId === null ? [] : [r.turnId])),
  );
  return rows
    .flatMap((r) =>
      r.turnId === null
        ? []
        : [
            {
              tool: r.tool,
              calls: r.calls,
              turnId: r.turnId,
              turnRef: requireTurnRef(refs, r.turnId),
            },
          ],
    )
    .sort((a, b) => b.calls - a.calls || a.tool.localeCompare(b.tool));
}

/** Failed logical calls that are no tool call (`retrieval_failed` omissions) in the range. */
async function failedRetrievals(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<number> {
  const [row] = await tx
    .select({ n: count() })
    .from(omission)
    .where(
      and(
        ...sliceFilters(omission, chain, query),
        eq(omission.kind, "retrieval_failed"),
      ),
    );
  return row?.n ?? 0;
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
