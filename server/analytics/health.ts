/**
 * Health of an environment (UX pass, phase 3, B1): the four tiles, the secondary figures, the
 * "Needs attention" rows and what is not measured, in one snapshot. It reuses the readers of the
 * metrics, the omissions and the data views, so every figure has the same rules as the view it
 * links to. A figure whose signals are missing is `unavailable` with the reason, never 0. Pure
 * function of the database: the caller opens the tenant transaction (`withEnvironment`).
 */
import { and, count, eq, inArray, max, sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import type { AgentRef } from "#shared/agent-read";
import {
  SIGNAL_CATALOG,
  type EnvironmentCapabilities,
  type SignalId,
} from "#shared/capabilities";
import {
  DATA_VIEW_CATALOG,
  available,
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
  type HealthFigureId,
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
import { OMISSION_CATALOG } from "#shared/omissions";
import { buildCapabilities } from "#shared/signal-capabilities";
import { agent, environmentSignal, toolCall, turn } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { indexHealth, sourceFreshness } from "./data-views";
import { readNeverRetrieved } from "./data-views-retrieval";
import { withoutJit } from "./lineage";
import {
  anyRetrievalCall,
  environmentMetrics,
  presentSignals,
  unavailableWhy,
} from "./metrics";
import { inChain, logicalCallKey, sliceFilters } from "./slice";
import { omission } from "./views";

const DAY_MS = 86_400_000;

/** Signals each figure needs: the first missing one that this version collects is its unlock. */
const FIGURE_REQUIRES: Record<HealthFigureId, readonly SignalId[]> = {
  stale: METRIC_CATALOG.C6.requires,
  "missing-retrieval": OMISSION_CATALOG.no_retrieval.requires,
  "never-retrieved": DATA_VIEW_CATALOG["never-retrieved"].requires,
  "failed-tools": OMISSION_CATALOG.tool_failed.requires,
  "context-used": METRIC_CATALOG.M8.requires,
  "index-lag": DATA_VIEW_CATALOG["index-health"].requires,
};

/** Every figure that can be "not measured", in display order. */
const FIGURE_IDS: readonly HealthFigureId[] = [
  ...HEALTH_TILES,
  "context-used",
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
): Promise<{ total: number; byDay: HealthSummary["turnsByDay"] }> {
  const where = [...inChain(turn, chain), ...turnRange(query)];
  const [row] = await tx
    .select({
      n: count(),
      newest: sql`max(${occurredAt})`.mapWith(turn.startedAt),
    })
    .from(turn)
    .where(and(...where));
  const total = row?.n ?? 0;
  const end =
    query.to !== undefined
      ? new Date(Date.parse(query.to) - 1)
      : (row?.newest ?? new Date());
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
  return { total, byDay };
}

/** Logical tool calls in the range (a client and server pair counts once), any kind. */
async function logicalCalls(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<number> {
  const [row] = await tx
    .select({
      n: sql`count(distinct (${toolCall.turnId}, ${logicalCallKey}))`.mapWith(
        Number,
      ),
    })
    .from(toolCall)
    .innerJoin(turn, eq(turn.id, toolCall.turnId))
    .where(and(...inChain(toolCall, chain), ...turnRange(query)));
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
): Promise<{ tool: string; calls: number; turnId: number }[]> {
  const rows = await tx
    .select({
      tool: toolCall.toolName,
      calls: count(),
      turnId: max(omission.turnId),
    })
    .from(omission)
    .innerJoin(toolCall, eq(toolCall.id, sql`${omission.toolCallIds}[1]`))
    .where(
      and(
        ...sliceFilters(omission, chain, query),
        eq(omission.kind, "tool_failed"),
      ),
    )
    .groupBy(toolCall.toolName);
  return rows
    .flatMap((r) =>
      r.turnId === null
        ? []
        : [{ tool: r.tool, calls: r.calls, turnId: r.turnId }],
    )
    .sort((a, b) => b.calls - a.calls || a.tool.localeCompare(b.tool));
}

const staleRow = z.object({
  source_id: z.string(),
  turns: z.number(),
  deleted: z.boolean(),
  total: z.number(),
});

/**
 * Documents served stale (C6 `stale`) in the range, by turns, most first: the first
 * {@link MAX_ATTENTION} and how many there are in all.
 */
async function staleDocuments(
  tx: TenantTx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<{ rows: z.infer<typeof staleRow>[]; total: number }> {
  await withoutJit(tx);
  const result = await tx.execute(sql`
    select source_id, count(distinct turn_id)::int as turns,
           bool_or(source_reason_code = 'source_deleted') as deleted,
           (count(*) over ())::int as total
    from c6_slice(${chain.tenantId}, ${chain.projectId}, ${chain.environmentId},
      ${query.from ?? null}::timestamptz, ${query.to ?? null}::timestamptz, null::bigint)
    where source_state = 'stale' and source_id is not null
    group by source_id
    order by turns desc, source_id
    limit ${MAX_ATTENTION}`);
  const rows = result.map((r) => staleRow.parse(r));
  return { rows, total: rows[0]?.total ?? 0 };
}

/** Signals active over the signals this version collects, and the stopped ones. */
async function capabilitiesOf(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<EnvironmentCapabilities> {
  const rows = await tx
    .select({
      signal: environmentSignal.signal,
      firstSeen: environmentSignal.firstSeen,
      lastSeen: environmentSignal.lastSeen,
      num: environmentSignal.coverageNum,
      den: environmentSignal.coverageDen,
    })
    .from(environmentSignal)
    .where(and(...inChain(environmentSignal, chain)));
  return buildCapabilities(chain.environmentId, rows);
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
  const sourcesKnown = DATA_VIEW_CATALOG.sources.requires
    .concat(DATA_VIEW_CATALOG["index-health"].requires)
    .every((s) => present.has(s));

  const [
    metrics,
    turns,
    calls,
    noRetrieval,
    failed,
    never,
    index,
    caps,
    sources,
  ] = await Promise.all([
    environmentMetrics(tx, chain, query),
    turnsOf(tx, chain, query),
    failedWhy === null ? logicalCalls(tx, chain, query) : 0,
    noRetrievalWhy === null ? noRetrievalByAgent(tx, chain, query) : [],
    failedWhy === null ? failedByTool(tx, chain, query) : [],
    readNeverRetrieved(tx, chain, { ...query, level: "documents", limit: 1 }),
    indexHealth(tx, chain, query),
    capabilitiesOf(tx, chain),
    sourcesKnown
      ? sourceFreshness(tx, chain, { ...query, limit: MAX_ATTENTION })
      : null,
  ]);
  const stale = metricFigure(metrics.metrics, "C6");
  const staleDocs =
    stale.status === "unavailable"
      ? { rows: [], total: 0 }
      : await staleDocuments(tx, chain, query);

  const noRetrievalTurns = noRetrieval.reduce((n, r) => n + r.turns, 0);
  const failedCalls = failed.reduce((n, r) => n + r.calls, 0);
  const neverResult = never.result;
  const tiles: Record<HealthTileId, Figure<Ratio>> = {
    stale,
    "missing-retrieval":
      noRetrievalWhy === null
        ? ratioFigure(noRetrievalTurns, turns.total, "No turns in this range")
        : unavailable(noRetrievalWhy.reason, noRetrievalWhy.unlockedBy),
    "never-retrieved":
      neverResult.status === "unavailable"
        ? unavailable(
            neverResult.reason,
            neverResult.unlockedBy,
            neverResult.docsPath,
          )
        : neverResult.status === "partial"
          ? partial(
              neverResult.value.total,
              neverResult.reason,
              neverResult.unlockedBy,
              neverResult.docsPath,
            )
          : available(neverResult.value.total),
    "failed-tools":
      failedWhy === null
        ? ratioFigure(failedCalls, calls, "No tool calls in this range")
        : unavailable(failedWhy.reason, failedWhy.unlockedBy),
  };
  const lag = index.lag;
  const indexLag: Figure<Pick<LagStats, "medianS" | "p95S">> =
    lag.status === "unavailable"
      ? lag
      : lag.status === "partial"
        ? partial(
            { medianS: lag.value.medianS, p95S: lag.value.p95S },
            lag.reason,
            lag.unlockedBy,
            lag.docsPath,
          )
        : available({ medianS: lag.value.medianS, p95S: lag.value.p95S });
  const contextUsed = metricFigure(metrics.metrics, "M8");

  const collected = caps.signals.filter((s) => s.collected);
  const attention: AttentionItem[] = [
    ...failed.map((f): AttentionItem => ({ kind: "failed_tool", ...f })),
    ...staleDocs.rows.map((d): AttentionItem => ({
      kind: "stale_document",
      documentRef: d.source_id,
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
    tiles,
    turnsByDay: turns.byDay,
    contextUsed,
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
      { ...tiles, "context-used": contextUsed, "index-lag": indexLag },
      present,
    ),
  };
}
