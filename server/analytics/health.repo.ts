/**
 * Health of an environment (UX pass, phase 3, B1): the four tiles, the secondary figures, the
 * "Needs attention" rows and what is not measured, in one snapshot. It reuses the readers of the
 * metrics, the omissions and the data views, so every figure has the same rules as the view it
 * links to. A figure whose signals are missing is `unavailable` with the reason, never 0. Pure
 * function of the database: the caller opens the tenant transaction (`withEnvironment`).
 */
import { sourceTitles } from "./display-facts.repo";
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
import { turnRefOf } from "./refs.repo";
import { activityPredicate } from "../trace/trace.repo";
import type { LedgerContext } from "../ledger";
import { canReadKeys } from "../environments/environments.rules";
import type { TenantContext } from "../utils/tenant-context";
import { dbOf, type Tx } from "../utils/tenant";
import { indexLag as readIndexLag, sourceFreshness } from "./data-views.repo";
import { readNeverRetrieved } from "./data-views-retrieval.repo";
import { readDelivered } from "./delivered.repo";
import { healthData, seriesDays } from "./health-data.repo";
import {
  staleContextAggregate,
  withoutJit,
  type StaleContextAggregate,
} from "./lineage.repo";
import {
  anyRetrievalCall,
  environmentMetrics,
  presentSignals,
  signalRows,
  unavailableWhy,
} from "./metrics.repo";
import { agentRefOf } from "./slice.repo";
import {
  NO_RETRIEVAL_ROW,
  windowTurnCtes,
  withoutNestedLoops,
} from "./turn-sql.repo";

const DAY_MS = 86_400_000;

/** Signals each figure needs: the first missing one that this version collects is its unlock. */
const FIGURE_REQUIRES: Record<HealthFigureId, readonly SignalId[]> = {
  stale: METRIC_CATALOG["stale-context"].requires,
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

const dayRow = z.object({ day: z.string(), n: z.coerce.number() });
const lastRow = z.object({ at: z.string().nullable() });

/**
 * Turns in the range, and per UTC day for the sparkline (ending at `to`).
 * Turns are those of `windowTurnCtes` (step turns are not counted); the range bounds the time the
 * spans were received, the days are the start of the turn.
 */
async function turnsOf(
  tx: Tx,
  chain: LedgerContext,
  query: HealthQuery,
  total: number,
): Promise<{
  total: number;
  byDay: HealthSummary["turnsByDay"];
  lastTurnAt: Date | null;
}> {
  // The newest activity span of the environment: one probe of index I1 in descending order.
  const [lastSpan] = await dbOf(tx).execute(sql`
    select s.started_at::text as at from span s
    where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
      and s.environment_id = ${chain.environmentId} and ${activityPredicate}
    order by s.received_at desc limit 1`);
  const last = lastRow.parse(lastSpan ?? { at: null }).at;
  const lastTurnAt = last === null ? null : new Date(last);
  // The sparkline ends at the last instant of the range.
  const end = new Date(Date.parse(query.to) - 1);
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
          dbOf(tx).execute(sql`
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

const windowRow = z.object({
  k: z.enum([
    "turns",
    "tool_calls",
    "other_calls",
    "failed_other",
    "no_retrieval",
    "failed_tool",
  ]),
  n: z.coerce.number(),
  agent: z.string().nullable(),
  agent_name: z.string().nullable(),
  agent_service: z.string().nullable(),
  tool: z.string().nullable(),
  trace_id: z.string().nullable(),
  span: z.string().nullable(),
  trace_turn: z.boolean().nullable(),
});

/** What the turns and calls of the range say, from one pass over `windowTurnCtes`. */
interface WindowFigures {
  /** Turns of the range (step turns are not counted). */
  turns: number;
  /** Logical calls, a client and server pair counting once: the tool calls (see `isToolCallSpan`). */
  toolCalls: number;
  /** Logical calls that are no tool call (generic retrieval, rerank). */
  otherCalls: number;
  /** Failed logical calls that are no tool call (`retrieval_failed` omissions). */
  failedOtherCalls: number;
  /** Turns without retrieval per agent (`no_retrieval` omissions), most first. */
  noRetrieval: { agent: AgentRef | null; turns: number }[];
  /** Failed logical calls per tool (`tool_failed` omissions), with the newest turn, most first. */
  failedByTool: { tool: string; calls: number; turnRef: string }[];
}

const noText = sql`null::text`;

/**
 * Every figure of Health that reads the turns and calls of the range, in one statement: the CTEs
 * of `windowTurnCtes` are evaluated once and each figure is one small aggregate over them (they
 * were six statements, each one evaluating the window again).
 */
async function windowFigures(
  tx: Tx,
  chain: LedgerContext,
  query: HealthQuery,
): Promise<WindowFigures> {
  // The name of a logical call: its tool-call row first, then its server row, as in the Tools view (`actions.ts`).
  const rows = (
    await withoutNestedLoops(tx, () =>
      dbOf(tx).execute(sql`
    with ${windowTurnCtes(chain, query)},
    g as (select bool_or(c.is_tool) as tool, bool_or(c.status = 'error') as errored
          from calls c group by c.trace_id, c.turn_span, c.lkey),
    failed as (
      select c.trace_id, t.ref_span, t.trace_turn, t.started_at,
             (array_agg(c.name order by (c.name = ${UNNAMED_TOOL}), c.is_tool desc, (c.side = 'server') desc, c.id))[1] as tool
      from calls c join tstat t on t.trace_id = c.trace_id and t.turn_span is not distinct from c.turn_span
      group by c.trace_id, c.turn_span, t.ref_span, t.trace_turn, t.started_at, c.lkey
      having bool_or(c.is_tool and c.status = 'error'))
    select 'turns' as k, count(*) as n, ${noText} as agent, ${noText} as agent_name, ${noText} as agent_service,
           ${noText} as tool, ${noText} as trace_id, ${noText} as span, null::boolean as trace_turn
    from turns
    union all
    select 'tool_calls', count(*), ${noText}, ${noText}, ${noText}, ${noText}, ${noText}, ${noText}, null::boolean
    from g where tool
    union all
    select 'other_calls', count(*), ${noText}, ${noText}, ${noText}, ${noText}, ${noText}, ${noText}, null::boolean
    from g where not tool
    union all
    select 'failed_other', count(*), ${noText}, ${noText}, ${noText}, ${noText}, ${noText}, ${noText}, null::boolean
    from g where errored and not tool
    union all
    select 'no_retrieval', count(*), t.agent, min(t.agent_name), min(t.agent_service), ${noText}, ${noText}, ${noText}, null::boolean
    from tstat t where ${NO_RETRIEVAL_ROW} and not t.has_action group by t.agent
    union all
    select 'failed_tool', count(*), ${noText}, ${noText}, ${noText}, f.tool,
           (array_agg(f.trace_id order by f.started_at desc nulls last, f.trace_id))[1],
           (array_agg(f.ref_span order by f.started_at desc nulls last, f.trace_id))[1],
           (array_agg(f.trace_turn order by f.started_at desc nulls last, f.trace_id))[1]
    from failed f group by f.tool`),
    )
  ).map((r) => windowRow.parse(r));
  const total = (k: z.infer<typeof windowRow>["k"]): number =>
    rows.find((r) => r.k === k)?.n ?? 0;
  // The turn span of a trace turn is the trace's earliest parentless span, which need not be an
  // activity span: it is looked up for the one row of each tool, after the narrowing.
  const failed = rows.filter((r) => r.k === "failed_tool");
  const roots = new Map<string, string>();
  for (const r of failed) {
    if (r.trace_turn !== true || r.trace_id === null) continue;
    const [root] = await dbOf(tx).execute(sql`
      select s.span_id from span s
      where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
        and s.environment_id = ${chain.environmentId} and s.trace_id = ${r.trace_id}
      order by (s.parent_span_id is not null), s.started_at nulls last, s.span_id limit 1`);
    const id = z.object({ span_id: z.string() }).safeParse(root);
    if (id.success) roots.set(r.trace_id, id.data.span_id);
  }
  return {
    turns: total("turns"),
    toolCalls: total("tool_calls"),
    otherCalls: total("other_calls"),
    failedOtherCalls: total("failed_other"),
    noRetrieval: rows
      .filter((r) => r.k === "no_retrieval")
      .map((r) => ({
        agent:
          r.agent === null
            ? null
            : agentRefOf(r.agent, r.agent_service, r.agent_name),
        turns: r.n,
      }))
      .sort((a, b) => b.turns - a.turns),
    failedByTool: failed
      .map((r) => ({
        tool: r.tool ?? "",
        calls: r.n,
        turnRef: turnRefOf({
          traceId: r.trace_id ?? "",
          spanId: roots.get(r.trace_id ?? "") ?? r.span ?? "",
        }),
      }))
      .sort((a, b) => b.calls - a.calls || a.tool.localeCompare(b.tool)),
  };
}

/** Signals active over the signals this version collects, and the stopped ones. */
async function capabilitiesOf(
  tx: Tx,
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
 * `c6_slice` the stale tile already evaluated (one more pass over it), not the chain rule:
 * that one walks the chain of one item at a time, so over a range it would cost a walk per item
 * for the same verdict (UC20: the two agree).
 */
function freshnessFigure(
  c6: StaleContextAggregate | undefined,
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
  tx: Tx,
  chain: LedgerContext,
  query: HealthQuery,
  ctx: Pick<TenantContext, "role">,
): Promise<HealthSummary> {
  // Every statement below is a large aggregate or a probe: none gains from JIT compiling it.
  await withoutJit(tx);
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
    unavailableWhy(METRIC_CATALOG["stale-context"], present, hasRetrieval) ===
    null
      ? staleContextAggregate(tx, chain, query, {
          staleSources: MAX_ATTENTION,
          turnCounts: true,
        })
      : Promise.resolve(undefined);
  // One connection runs the statements one after the other, so the readers go in two batches:
  // the ones that need nested loops (the default plan), then the window aggregates that run with
  // them off (`withoutNestedLoops`). Mixed, a reader of the first kind would run under the setting
  // of the second, and a plan with no nested loop turns a per-row probe into a scan of the table.
  const [never, indexLagFigure, caps, sources, delivered, data, c6Slice] =
    await Promise.all([
      readNeverRetrieved(tx, chain, { ...query, level: "documents", limit: 1 }),
      readIndexLag(tx, chain),
      capabilitiesOf(tx, chain),
      sourcesKnown
        ? sourceFreshness(tx, chain, { ...query, limit: MAX_ATTENTION })
        : null,
      readDelivered(tx, chain, query),
      healthData(tx, chain, query, { canReadKeys: canReadKeys(ctx.role) }),
      c6,
    ]);
  const [metrics, windowed] = await Promise.all([
    environmentMetrics(tx, chain, query, c6Slice, ["stale-context"]),
    windowFigures(tx, chain, query).then(async (w) => ({
      ...w,
      sparkline: await turnsOf(tx, chain, query, w.turns),
    })),
  ]);
  const turns = windowed.sparkline;
  const calls = failedWhy === null ? windowed.toolCalls : 0;
  const retrievalCalls = retrievalFailedWhy === null ? windowed.otherCalls : 0;
  const retrievalFailed =
    retrievalFailedWhy === null ? windowed.failedOtherCalls : 0;
  const noRetrieval = noRetrievalWhy === null ? windowed.noRetrieval : [];
  const failed = failedWhy === null ? windowed.failedByTool : [];
  const stale = metricFigure(metrics.metrics, "stale-context");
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
  const indexLag: Figure<Pick<LagStats, "medianSeconds" | "p95Seconds">> =
    mapFigure(indexLagFigure, (v) => ({
      medianSeconds: v.medianSeconds,
      p95Seconds: v.p95Seconds,
    }));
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
    range: { from: query.from, to: query.to },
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
