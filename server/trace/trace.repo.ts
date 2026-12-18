/**
 * Trace data layer: the span projection (written from the ledger on append and by the rebuild),
 * its state against the ledger, the SQL fragments the readers share, and the reads of the trace
 * and span lists and of one trace. The rules are in `trace.rules.ts`, the use cases in
 * `trace.service.ts`.
 */
import {
  and,
  asc,
  eq,
  getTableColumns,
  gt,
  inArray,
  sql,
  type SQL,
} from "drizzle-orm";
import { drizzle } from "drizzle-orm/postgres-js";
import type { PgTable } from "drizzle-orm/pg-core";
import postgres from "postgres";
import { z } from "zod";
import type {
  SpansQuery,
  SpanSort,
  SpanSummary,
  TraceLinks,
  TraceSort,
  TracesQuery,
  TraceWindow,
} from "#shared/trace-read";
import { conversationRefOf, turnRefOf } from "../analytics/refs.repo";
import { labelTraces } from "../analytics/trace-labels.repo";
import * as schema from "../db/schema";
import {
  endUserErasureTrace,
  evidenceChainHead,
  evidenceEvent,
  span,
  spanArtifactPair,
  spanArtifactRef,
  spanChunk,
  spanDocument,
  spanEvent,
  spanLink,
  spanRebuildCursor,
} from "../db/schema";
import { notFound } from "../errors";
import {
  latestStoredContent,
  type AppendHook,
  type AppendInfo,
  type LedgerContext,
} from "../ledger";
import { atOrAfterFloor } from "../db/ledger-floor";
import { useDb } from "../utils/db";
import { dbOf, type TenantTx, type Tx } from "../utils/tenant";
import {
  Attributes,
  resourcePayloadSchema,
  scopePayloadSchema,
  spanEventSchema,
} from "./types";
import {
  spanParts,
  spanKindName,
  timestampOf,
  type SpanParts,
} from "./span-parts";
import { PROJECTION_TAG } from "./projection-tag";
import { conversationRefOf as conversationRef, spanLinkOf } from "./refs";
import {
  ascending,
  encodeCursor,
  kind,
  makeKey,
  pageResult,
  sortValue,
  spanRow,
  traceRow,
  type Prepared,
  type Sort,
  type TextCursor,
} from "./trace.rules";

/** A row of `span`, as stored. */
export type SpanRow = typeof span.$inferSelect;
/** A row of `span` to write. */
export type SpanInsert = typeof span.$inferInsert;
/** A row of `span_document` to write. */
export type SpanDocumentInsert = typeof spanDocument.$inferInsert;
/** A row of `span_chunk` to write. */
export type SpanChunkInsert = typeof spanChunk.$inferInsert;
/** A row of `span_artifact_ref` to write. */
export type SpanArtifactRefInsert = typeof spanArtifactRef.$inferInsert;
/** A row of `span_artifact_pair` to write. */
export type SpanArtifactPairInsert = typeof spanArtifactPair.$inferInsert;
/** A row of `span_link` to write. */
export type SpanLinkInsert = typeof spanLink.$inferInsert;
/** A row of `span_event` to write. */
export type SpanEventInsert = typeof spanEvent.$inferInsert;

// ---- SQL fragments shared with the readers ----

/**
 * Spans that play a role in a turn: an agent span, an LLM span or a tool span. Matches the WHERE of
 * index I1 (`turn_kind = 'agent' or llm_operation is not null or tool_name is not null or tool_kind
 * is not null`), so a read that narrows with it can be answered from that partial index. Columns
 * are unqualified: use it where `span` is the only table in scope.
 */
export const activityPredicate: SQL = activityOf();

/** {@link activityPredicate} over the columns of the table alias `alias` (unqualified when omitted). */
export function activityOf(alias?: string): SQL {
  const c = (column: string): SQL =>
    alias === undefined ? sql.raw(column) : sql.raw(`${alias}.${column}`);
  return sql`(${c("turn_kind")} = 'agent' or ${c("llm_operation")} is not null or ${c("tool_name")} is not null or ${c("tool_kind")} is not null)`;
}

/** The latest version (highest `seq`) of each span of an already narrowed `source`; never the whole table. */
export function latestVersionOf(source: SQL, columns: SQL): SQL {
  return sql`select distinct on (n.tenant_id, n.project_id, n.environment_id, n.trace_id, n.span_id) ${columns} from (${source}) n order by n.tenant_id, n.project_id, n.environment_id, n.trace_id, n.span_id, n.seq desc`;
}

/** The chain key of a table or view with the chain-key columns, as a filter on `alias`. */
export function chainFilter(alias: string, chain: LedgerContext): SQL {
  const a = sql.raw(alias);
  return sql`${a}.tenant_id = ${chain.tenantId} and ${a}.project_id = ${chain.projectId} and ${a}.environment_id = ${chain.environmentId}`;
}

/** {@link chainFilter} for a row `alias` of `span`: also received on or after the ledger retention floor. */
export function spanChainFilter(alias: string, chain: LedgerContext): SQL {
  return sql`${chainFilter(alias, chain)} and ${atOrAfterFloor(alias, chain)}`;
}

/**
 * A row `alias` of `span` that is the latest version of its span (the table keeps one row per
 * received event). One probe of `span_identity_idx`, so run it on rows that are already narrowed.
 * `anti` (default) is a `not exists`, which the planner may run as an anti join. `probe` is the same
 * test as a scalar subquery on the highest `seq`, which it always runs as one index probe per row:
 * for reads that run with nested loops off (`withoutNestedLoops`), where an anti join would scan
 * every span of the environment.
 */
export function latestSpan(
  alias: string,
  chain: LedgerContext,
  form: "anti" | "probe" = "anti",
): SQL {
  const a = sql.raw(alias);
  if (form === "probe") {
    return sql`${a}.seq >= (select max(l.seq) from span l where ${chainFilter("l", chain)}
      and l.trace_id = ${a}.trace_id and l.span_id = ${a}.span_id)`;
  }
  return sql`not exists (select 1 from span l where ${chainFilter("l", chain)}
    and l.trace_id = ${a}.trace_id and l.span_id = ${a}.span_id and l.seq > ${a}.seq)`;
}

// ---- Reads of the trace and span lists ----

/** The columns of a span that the trace and span lists read. */
const READ_COLUMNS = sql`n.trace_ref, n.span_ref, n.trace_id, n.span_id, n.parent_span_id, n.name, n.kind, n.service_name, n.scope_name, n.scope_version, n.started_at, n.ended_at, n.received_at, n.duration_ms, n.status`;
/** The latest version of each span of `scope` (`latestVersionOf`) as a derived table. */
const latestOf = (scope: SQL): SQL => {
  const rows = sql`select * from span where ${scope}`;
  return sql`(${latestVersionOf(rows, READ_COLUMNS)}) t`;
};
/** Title of a trace over its spans (an aggregate): see `aggregate`. The sort and the cursor use it. */
const traceTitle = sql`(array_agg(name order by (parent_span_id is not null), started_at nulls last, name collate "C"))[1]`;
/** The text sort value of one span or one trace, the same as `spanValue` and `traceValue`. */
function anchorValue(type: "span" | "trace", byName: boolean): SQL {
  if (type === "span")
    return byName
      ? sql`lower(name) collate "C"`
      : sql`lower(service_name) collate "C"`;
  // A trace sorts by its title, or by its first service name.
  return byName
    ? sql`lower(${traceTitle}) collate "C"`
    : sql`lower(min(service_name collate "C")) collate "C"`;
}

/**
 * The stored text sort value of the span or trace a text-anchored cursor names, in its window
 * (zero or one row: the trace has no span left in the window when it is zero).
 */
export async function textAnchorRows(
  uow: Tx,
  chain: LedgerContext,
  query: SpansQuery | TracesQuery,
  type: "span" | "trace",
  window: TraceWindow,
  cursor: TextCursor,
): Promise<{ value: string | null }[]> {
  const normalized = anchorValue(type, query.sort.startsWith("name_"));
  const where = sql`tenant_id=${chain.tenantId} and project_id=${chain.projectId} and environment_id=${chain.environmentId} and trace_ref=${cursor.traceRef} and ${atOrAfterFloor("span", chain)} and received_at >= ${window.from}::timestamptz and received_at < ${window.to}::timestamptz`;
  const spanScope = sql`${where} and span_ref=${cursor.spanRef}`;
  const result = await dbOf(uow).execute(
    type === "span"
      ? sql`select ${normalized} as value from ${latestOf(spanScope)}`
      : sql`select ${normalized} as value from ${latestOf(where)} having count(*) > 0`,
  );
  return z.array(z.object({ value: z.string().nullable() })).parse(result);
}

/** What narrows the rows before the latest version is chosen: the chain key, the window and the ids. */
function scope(
  chain: LedgerContext,
  query: SpansQuery | TracesQuery,
  window: TraceWindow,
): SQL {
  const parts: SQL[] = [
    sql`tenant_id=${chain.tenantId}`,
    sql`project_id=${chain.projectId}`,
    sql`environment_id=${chain.environmentId}`,
    atOrAfterFloor("span", chain),
    sql`received_at >= ${window.from}::timestamptz`,
    sql`received_at < ${window.to}::timestamptz`,
  ];
  if (query.traceId) parts.push(sql`trace_id=${query.traceId}`);
  if ("spanId" in query && query.spanId)
    parts.push(sql`span_id=${query.spanId}`);
  return sql.join(parts, sql` and `);
}
/** The filters on attributes, judged on the latest version of each span (columns of `READ_COLUMNS`). */
function attributeFilters(query: SpansQuery | TracesQuery): SQL {
  const parts: SQL[] = [sql`true`];
  if (query.service) parts.push(sql`service_name=${query.service}`);
  if (query.status) parts.push(sql`status=${query.status}`);
  if (query.q) {
    const term = `%${query.q.replace(/[\\%_]/g, "\\$&")}%`;
    parts.push(
      sql`(name ilike ${term} or trace_id ilike ${term} or span_id ilike ${term})`,
    );
  }
  return sql.join(parts, sql` and `);
}
function order(sort: Sort, value: SQL, ref: SQL) {
  return ascending(sort)
    ? sql`${value} asc nulls last, ${ref} asc`
    : sql`${value} desc nulls last, ${ref} asc`;
}
function after(sort: Sort, value: SQL, ref: SQL, p: Prepared) {
  if (!p.ref) return sql`true`;
  if (p.value === null) return sql`${value} is null and ${ref}>${p.ref}`;
  const v =
    kind(sort) === "timestamp" ? sql`${p.value}::timestamptz` : sql`${p.value}`;
  return ascending(sort)
    ? sql`(${value}>${v} or ${value} is null or (${value}=${v} and ${ref}>${p.ref}))`
    : sql`(${value}<${v} or ${value} is null or (${value}=${v} and ${ref}>${p.ref}))`;
}
/**
 * The cursor of a received-time sort (`newest`, `oldest`) as a bound on `received_at`, so an index
 * on it starts at the cursor instead of reading the rows before it. It only repeats what `after`
 * says for the sort value (`received_at <= c` for `newest`, `>= c` for `oldest`): no result changes.
 */
function receivedBound(sort: Sort, p: Prepared): SQL {
  if (typeof p.value !== "string" || (sort !== "newest" && sort !== "oldest"))
    return sql`true`;
  const v = sql`${p.value}::timestamptz`;
  return sort === "newest"
    ? sql`received_at <= ${v}`
    : sql`received_at >= ${v}`;
}
const spanColumns = sql`trace_ref as "traceRef", span_ref as "spanRef", trace_id as "traceId", span_id as "spanId", parent_span_id as "parentSpanId", name, kind, service_name as "serviceName", scope_name as "scopeName", scope_version as "scopeVersion", started_at as "startedAt", ended_at as "endedAt", received_at as "receivedAt", duration_ms as "durationMs", status`;
/**
 * `name` of a trace is the name of its root span (no parent), the earliest when there are several;
 * a trace whose root has not arrived (partial) takes its earliest span instead.
 */
const aggregate = sql`trace_ref as "traceRef", min(trace_id) as "traceId", min(started_at) as "firstStartedAt", max(ended_at) as "lastEndedAt", max(received_at) as "lastReceivedAt", case when max(ended_at)>=min(started_at) then (extract(epoch from (max(ended_at)-min(started_at)))*1000)::float8 end as "durationMs", count(*)::int as "spanCount", count(*) filter (where status='error')::int as "errorCount", count(*) filter (where parent_span_id is null)::int as "rootCount", coalesce((array_agg(distinct service_name collate "C" order by service_name collate "C") filter (where service_name is not null))[1:20], array[]::text[]) as "serviceNames", (array_agg(distinct name collate "C" order by name collate "C"))[1:20] as "spanNames", ${traceTitle} as "name"`;
const spanValue: Record<SpanSort, SQL> = {
  newest: sql`received_at`,
  oldest: sql`received_at`,
  duration_desc: sql`duration_ms`,
  duration_asc: sql`duration_ms`,
  name_asc: sql`lower(name) collate "C"`,
  name_desc: sql`lower(name) collate "C"`,
  service_asc: sql`lower(service_name) collate "C"`,
  service_desc: sql`lower(service_name) collate "C"`,
  status_asc: sql`status collate "C"`,
  status_desc: sql`status collate "C"`,
};
const traceValue: Record<TraceSort, SQL> = {
  newest: sql`"lastReceivedAt"`,
  oldest: sql`"lastReceivedAt"`,
  duration_desc: sql`"durationMs"`,
  duration_asc: sql`"durationMs"`,
  name_asc: sql`lower("name") collate "C"`,
  name_desc: sql`lower("name") collate "C"`,
  service_asc: sql`lower("serviceNames"[1]) collate "C"`,
  service_desc: sql`lower("serviceNames"[1]) collate "C"`,
  spans_asc: sql`"spanCount"`,
  spans_desc: sql`"spanCount"`,
  errors_asc: sql`"errorCount"`,
  errors_desc: sql`"errorCount"`,
};
/** List projected spans within the effective received-time window. */
export async function listSpans(
  uow: Tx,
  chain: LedgerContext,
  query: SpansQuery,
  p: Prepared,
) {
  const tx = dbOf(uow);
  const value = spanValue[query.sort],
    ref = sql`span_ref`;
  // Narrow first: the candidate rows of the page (window, filters, cursor, order, a few more than
  // the page), then the latest version of those rows only, then check that nothing newer exists
  // for those few spans. Older versions inside the candidates make the page short: read more rows.
  let candidates = (p.limit + 1) * 2;
  let result: Awaited<ReturnType<typeof tx.execute>>;
  /** More rows exist after the candidates read, and the page is not full. */
  let more = false;
  let narrowed: SQL | undefined;
  for (let round = 0; ; round++) {
    narrowed = sql`select * from span where ${scope(chain, query, p.window)} and ${receivedBound(query.sort, p)} and ${attributeFilters(query)} and ${after(query.sort, value, ref, p)} order by ${order(query.sort, value, ref)} limit ${candidates}`;
    const latest = latestVersionOf(
      narrowed,
      sql`${READ_COLUMNS}, n.tenant_id, n.project_id, n.environment_id, n.seq`,
    );
    result = await tx.execute(
      sql`select ${spanColumns}, ${value} as "sortValue" from (${latest}) t where not exists (select 1 from span later where later.tenant_id = t.tenant_id and later.project_id = t.project_id and later.environment_id = t.environment_id and later.trace_id = t.trace_id and later.span_id = t.span_id and later.seq > t.seq) order by ${order(query.sort, value, ref)} limit ${p.limit + 1}`,
    );
    if (result.length > p.limit) break;
    // Fewer rows than the page: stop when the candidates did not reach their cap.
    const probe = await tx.execute(
      sql`select 1 from (select 1 from span where ${scope(chain, query, p.window)} and ${receivedBound(query.sort, p)} and ${attributeFilters(query)} and ${after(query.sort, value, ref, p)} limit ${candidates + 1}) x offset ${candidates}`,
    );
    if (probe.length === 0) break;
    if (round >= 3) {
      more = true;
      break;
    }
    candidates *= 4;
  }
  const rows = z.array(spanRow.extend({ sortValue })).parse(result);
  const encodeAt = (last: {
    sortValue: z.infer<typeof sortValue>;
    traceRef: string;
    spanRef: string;
  }) =>
    encodeCursor(
      chain,
      "span",
      p,
      query.sort,
      makeKey(query.sort, last.sortValue),
      last.traceRef,
      last.spanRef,
    );
  const resultPage = pageResult(rows, p.limit, p.window, encodeAt);
  let nextCursor = resultPage.nextCursor;
  if (more && nextCursor === null && narrowed !== undefined) {
    // The rounds ran out before the page was full and rows remain: continue after the last candidate read.
    const [lastRead] = z
      .array(
        z.object({
          sortValue,
          traceRef: z.string(),
          spanRef: z.string(),
        }),
      )
      .parse(
        await tx.execute(
          sql`select ${value} as "sortValue", trace_ref as "traceRef", span_ref as "spanRef" from (${narrowed}) c order by ${order(query.sort, value, ref)} offset ${candidates - 1} limit 1`,
        ),
      );
    if (lastRead !== undefined) nextCursor = encodeAt(lastRead);
  }
  return {
    ...resultPage,
    nextCursor,
    items: resultPage.items.map((row) => spanRow.parse(row)),
  };
}
/** The columns of a span that the aggregate of a trace reads. */
const traceColumns = sql`trace_ref, trace_id, span_id, name, status, parent_span_id, service_name, started_at, ended_at, received_at`;
const traceRows = traceRow.extend({
  sortValue,
  beyond: z.boolean().nullable().optional(),
});
type TraceRows = z.infer<typeof traceRows>[];
/** One page of the trace summaries `grouped` selects (the `aggregate` columns); `extra` adds a column. */
async function pageOfTraces(
  tx: TenantTx,
  query: TracesQuery,
  p: Prepared,
  grouped: SQL,
  extra: SQL = sql``,
): Promise<TraceRows> {
  const value = traceValue[query.sort],
    ref = sql`"traceRef"`;
  const result = await tx.execute(
    sql`with grouped as materialized (${grouped}) select *, ${value} as "sortValue"${extra} from grouped where ${after(query.sort, value, ref, p)} order by ${order(query.sort, value, ref)} limit ${p.limit + 1}`,
  );
  return z.array(traceRows).parse(result);
}
// The summaries of the traces `candidates` names (a set of `"candidateRef"`): each trace over the
// latest receipt of each of its spans (any receipt time, one `lateral` index scan per trace), kept
// when that receipt is in the window.
const summariesOf = (chain: LedgerContext, p: Prepared, candidates: SQL): SQL =>
  sql`with candidates as materialized (${candidates}) select ${aggregate} from candidates c cross join lateral (select distinct on (trace_id, span_id) ${traceColumns} from span where tenant_id=${chain.tenantId} and project_id=${chain.projectId} and environment_id=${chain.environmentId} and ${atOrAfterFloor("span", chain)} and trace_ref = c."candidateRef" order by trace_id, span_id, seq desc) latest_spans where received_at >= ${p.window.from}::timestamptz and received_at < ${p.window.to}::timestamptz group by trace_ref`;
/** Rows of the first walk of the received index, and the most it grows to. */
const WALK_ROWS = 4000;
const WALK_MAX_ROWS = 256_000;
/** The rows the walk met (past `edge`) and the column that tells a summary is past it too. */
function edgeBounds(
  newest: boolean,
  edge: string | null,
): { met: SQL; beyond: SQL } {
  if (edge === null) return { met: sql`true`, beyond: sql`` };
  const at = sql`${edge}::timestamptz`;
  return newest
    ? {
        met: sql`received_at > ${at}`,
        beyond: sql`, "lastReceivedAt" > ${at} as beyond`,
      }
    : {
        met: sql`received_at < ${at}`,
        beyond: sql`, "lastReceivedAt" < ${at} as beyond`,
      };
}
/**
 * The page of `newest` or `oldest` over all spans, without reading the whole window: walks the
 * received-time index from the sort end for `rows` entries, summarizes only the traces it met and
 * keeps the page when it cannot be changed by a trace it did not meet. A trace it did not meet has
 * every receipt (of any version) past the last walked time `edge`, so its sort value
 * (the latest receipt, `newest`; the latest receipt of the traces, `oldest`) is not before `edge`
 * either; the page is complete when its last row is strictly before it. Else the walk grows; null
 * when it reached its limit. Valid whatever the order of `received_at` and `seq`: the summary of
 * a trace met does not use the walk, only which traces it covers.
 */
async function walkedTraces(
  tx: TenantTx,
  chain: LedgerContext,
  query: TracesQuery,
  p: Prepared,
): Promise<TraceRows | null> {
  const newest = query.sort === "newest";
  const range = sql`tenant_id=${chain.tenantId} and project_id=${chain.projectId} and environment_id=${chain.environmentId} and ${atOrAfterFloor("span", chain)} and received_at >= ${p.window.from}::timestamptz and received_at < ${p.window.to}::timestamptz and ${receivedBound(query.sort, p)}`;
  const direction = newest ? sql`desc nulls last` : sql`asc nulls last`;
  for (
    let rows = Math.max(WALK_ROWS, p.limit * 100);
    rows <= WALK_MAX_ROWS;
    rows *= 8
  ) {
    // The time of the first row left out; none when the walk reaches the end of the range.
    const [edgeRow] = z
      .array(z.object({ edge: z.string() }))
      .parse(
        await tx.execute(
          sql`select received_at::text as edge from span where ${range} order by received_at ${direction} offset ${rows - 1} limit 1`,
        ),
      );
    const edge = edgeRow?.edge ?? null;
    const { met, beyond } = edgeBounds(newest, edge);
    const page = await pageOfTraces(
      tx,
      query,
      p,
      summariesOf(
        chain,
        p,
        sql`select trace_ref as "candidateRef" from span where ${range} and ${met} group by trace_ref`,
      ),
      beyond,
    );
    if (edge === null || page[p.limit]?.beyond === true) return page;
  }
  return null;
}
/** List trace summaries after filtering matching spans. */
export async function listTraces(
  uow: Tx,
  chain: LedgerContext,
  query: TracesQuery,
  p: Prepared,
) {
  const tx = dbOf(uow);
  const unfiltered = !(
    query.traceId ||
    query.service ||
    query.status ||
    query.q
  );
  let rows: TraceRows | null = null;
  if (unfiltered && (query.sort === "newest" || query.sort === "oldest"))
    rows = await walkedTraces(tx, chain, query, p);
  if (rows === null) {
    // Without filters every span of the window counts, so no candidate traces are needed; with
    // filters, the traces with a matching span at its latest receipt in the window.
    rows = await pageOfTraces(
      tx,
      query,
      p,
      unfiltered
        ? sql`select ${aggregate} from ${latestOf(scope(chain, query, p.window))} group by trace_ref`
        : summariesOf(
            chain,
            p,
            sql`select distinct trace_ref as "candidateRef" from ${latestOf(scope(chain, query, p.window))} where ${attributeFilters(query)}`,
          ),
    );
  }
  const resultPage = pageResult(rows, p.limit, p.window, (last) =>
    encodeCursor(
      chain,
      "trace",
      p,
      query.sort,
      makeKey(query.sort, last.sortValue),
      last.traceRef,
    ),
  );
  return {
    ...resultPage,
    items: resultPage.items.map((row) => traceRow.parse(row)),
  };
}
/** Most spans the trace detail returns. */
const MAX_DETAIL_SPANS = 1000;

/** Most turns and steps listed as links of one trace. */
const MAX_LINKS = 1000;

/**
 * The turns and pipeline steps of the trace `traceId` (raw id): the turns and the run of each step
 * as `labelTrace` gives them over the latest versions of its spans. `seq` is null: the order of a
 * turn in its conversation is not a fact of one trace.
 */
async function traceLinks(
  tx: TenantTx,
  chain: LedgerContext,
  traceId: string,
): Promise<TraceLinks> {
  const trace = (await labelTraces(tx, chain, [traceId])).get(traceId);
  if (trace === undefined) return { turns: [], steps: [] };
  const turns = trace.labels.turns
    .slice()
    .sort(
      (a, b) =>
        (a.startedAt ?? "").localeCompare(b.startedAt ?? "", "en") ||
        a.turnSpanId.localeCompare(b.turnSpanId, "en"),
    )
    .slice(0, MAX_LINKS)
    .map((t) => ({
      ref: turnRefOf({ traceId, spanId: t.turnSpanId }),
      spanRef: spanLinkOf(chain.environmentId, traceId, t.turnSpanId).spanRef,
      conversationRef:
        t.conversation.value === null
          ? null
          : conversationRefOf(chain.environmentId, t.conversation.value),
      seq: null,
    }));
  const stepSpans = trace.spans
    .filter((s) => s.stepName !== null)
    .sort(
      (a, b) =>
        (a.startedAt ?? "").localeCompare(b.startedAt ?? "", "en") ||
        a.spanId.localeCompare(b.spanId, "en"),
    )
    .slice(0, MAX_LINKS);
  const names = new Map(
    z
      .array(z.object({ pipelineRef: z.string(), name: z.string() }))
      .parse(
        await tx.execute(
          sql`select pipeline_ref as "pipelineRef", min(pipeline_name) as name from span
              where tenant_id=${chain.tenantId} and project_id=${chain.projectId} and environment_id=${chain.environmentId}
                and ${atOrAfterFloor("span", chain)} and trace_id=${traceId} and pipeline_ref is not null and pipeline_name is not null
              group by pipeline_ref`,
        ),
      )
      .map((r) => [r.pipelineRef, r.name] as const),
  );
  return {
    turns,
    steps: stepSpans.flatMap((s) => {
      const runRef = trace.labels.spans.get(s.spanId)?.run.value ?? null;
      return runRef === null
        ? []
        : [
            {
              spanRef: spanLinkOf(chain.environmentId, traceId, s.spanId)
                .spanRef,
              runRef,
              runName: names.get(runRef) ?? null,
            },
          ];
    }),
  };
}

/**
 * Return bounded observed spans and summary for one trace. The span `spanRef`, when the trace has
 * it, is always among the spans, even when the trace has more than `MAX_DETAIL_SPANS`.
 */
export async function detail(
  uow: Tx,
  chain: LedgerContext,
  traceRef: string,
  spanRef?: string,
) {
  const tx = dbOf(uow);
  const where = sql`tenant_id=${chain.tenantId} and project_id=${chain.projectId} and environment_id=${chain.environmentId} and ${atOrAfterFloor("span", chain)} and trace_ref=${traceRef}`;
  const [summary] = z
    .array(traceRow)
    .parse(
      await tx.execute(
        sql`select ${aggregate} from ${latestOf(where)} group by trace_ref`,
      ),
    );
  if (!summary) throw notFound("Trace not found");
  const wantedScope = sql`${where} and span_ref=${spanRef}`;
  const wanted = spanRef
    ? z
        .array(spanRow)
        .parse(
          await tx.execute(
            sql`select ${spanColumns} from ${latestOf(wantedScope)}`,
          ),
        )
    : [];
  const room = MAX_DETAIL_SPANS - wanted.length;
  const notWanted = spanRef ? sql` and span_ref<>${spanRef}` : sql``;
  const restScope = sql`${where}${notWanted}`;
  const rows = z
    .array(spanRow)
    .parse(
      await tx.execute(
        sql`select ${spanColumns} from ${latestOf(restScope)} order by span_id asc limit ${room + 1}`,
      ),
    );
  const spans: SpanSummary[] = [...wanted, ...rows.slice(0, room)].sort(
    // Code unit order, as `order by span_id` gives for the lowercase hex ids.
    (a, b) => Number(a.spanId > b.spanId) - Number(a.spanId < b.spanId),
  );
  const parents = [
    ...new Set(spans.flatMap((s) => (s.parentSpanId ? [s.parentSpanId] : []))),
  ];
  const found = parents.length
    ? z.array(z.object({ spanId: z.string() })).parse(
        await tx.execute(
          sql`select distinct span_id as "spanId" from span where ${where} and span_id in (${sql.join(
            parents.map((parent) => sql`${parent}`),
            sql`, `,
          )})`,
        ),
      )
    : [];
  const ids = new Set(found.map((s) => s.spanId));
  return {
    summary,
    spans,
    truncated: rows.length > room,
    missingParentCount: spans.filter(
      (s) => s.parentSpanId && !ids.has(s.parentSpanId),
    ).length,
    observation: "observed" as const,
    links: await traceLinks(tx, chain, summary.traceId),
  };
}

// ---- Span projection ----
type Event = typeof evidenceEvent.$inferSelect;
/** Restrict evidence to the full environment chain. */
const chainEvents = (c: LedgerContext) =>
  and(
    eq(evidenceEvent.tenantId, c.tenantId),
    eq(evidenceEvent.projectId, c.projectId),
    eq(evidenceEvent.environmentId, c.environmentId),
  );
/** Restrict projection cursors to the full environment chain. */
const chainCursor = (c: LedgerContext) =>
  and(
    eq(spanRebuildCursor.tenantId, c.tenantId),
    eq(spanRebuildCursor.projectId, c.projectId),
    eq(spanRebuildCursor.environmentId, c.environmentId),
  );
function duration(start: string, end: string): number | null {
  if (!/^\d+$/.test(start) || !/^\d+$/.test(end)) return null;
  const a = BigInt(start),
    b = BigInt(end),
    delta = b - a;
  if (
    a === BigInt(0) ||
    b === BigInt(0) ||
    delta < BigInt(0) ||
    delta > BigInt(Number.MAX_SAFE_INTEGER)
  )
    return null;
  return Number(delta) / 1e6;
}
/**
 * The span events to project: tombstones (end-user erasure) have no payload, and the
 * traces of a pending erasure stay hidden, so neither the append hook nor the rebuild brings
 * them back.
 */
async function projectable(
  tx: TenantTx,
  chain: LedgerContext,
  events: Event[],
): Promise<Event[]> {
  const live = events.filter((e) => e.kind === "span" && e.redactedAt === null);
  const traceIds = [
    ...new Set(live.flatMap((e) => (e.traceId === null ? [] : [e.traceId]))),
  ];
  if (traceIds.length === 0) return live;
  const erased = new Set(
    (
      await tx
        .select({ traceId: endUserErasureTrace.traceId })
        .from(endUserErasureTrace)
        .where(
          and(
            eq(endUserErasureTrace.tenantId, chain.tenantId),
            eq(endUserErasureTrace.projectId, chain.projectId),
            eq(endUserErasureTrace.environmentId, chain.environmentId),
            inArray(endUserErasureTrace.traceId, traceIds),
          ),
        )
    ).map((r) => r.traceId),
  );
  return live.filter((e) => e.traceId === null || !erased.has(e.traceId));
}
/**
 * Projects the span events: one `span` row per event (per `seq`), with its child rows. Every
 * received span is kept (a duplicate has its own row; each reader picks the latest version inside its own query). The same event
 * projected again (a rebuild, a change of the projection) overwrites its row and replaces its child rows.
 * Returns the number of `span` rows written.
 */
export async function projectEvents(
  tx: TenantTx,
  chain: LedgerContext,
  events: Event[],
): Promise<number> {
  const spans = (await projectable(tx, chain, events)).map((e) => ({
    event: e,
    payload: spanEventSchema.parse(e.payload),
  }));
  if (!spans.length) return 0;
  const [rs, ss] = await Promise.all([
    latestStoredContent(
      tx,
      chain,
      "resource",
      spans.map((s) => s.payload.resource_hash),
    ),
    latestStoredContent(
      tx,
      chain,
      "scope",
      spans.map((s) => s.payload.scope_hash),
    ),
  ]);
  const resources = new Map(
    rs.map((r) => [r.hash, resourcePayloadSchema.parse(r.payload)]),
  );
  const scopes = new Map(
    ss.map((r) => [r.hash, scopePayloadSchema.parse(r.payload)]),
  );
  const entries: Projected[] = spans.map(({ event, payload }) => {
    const resource = resources.get(payload.resource_hash),
      scope = scopes.get(payload.scope_hash),
      s = payload.span;
    if (!resource || !scope)
      throw new Error("trace projection: missing metadata");
    const { columns, ...lists } = spanParts({ span: s, resource, scope });
    const row: typeof span.$inferInsert = {
      ...chain,
      traceId: s.traceId,
      spanId: s.spanId,
      ...spanLinkOf(chain.environmentId, s.traceId, s.spanId),
      parentSpanId: s.parentSpanId || null,
      name: s.name,
      kind: spanKindName(s.kind),
      serviceName:
        new Attributes(resource.attributes).string("service.name") ?? null,
      scopeName: scope.name || null,
      scopeVersion: scope.version || null,
      startedAt: timestampOf(s.startTimeUnixNano),
      endedAt: timestampOf(s.endTimeUnixNano),
      receivedAt: event.receivedAt,
      durationMs: duration(s.startTimeUnixNano, s.endTimeUnixNano),
      status: ["unset", "ok", "error"][s.status.code] ?? "unset",
      seq: event.seq,
      ...columns,
      conversationRef:
        columns.conversationKey === null
          ? null
          : conversationRef(chain.environmentId, columns.conversationKey),
    };
    return { row, ...lists };
  });
  for (let i = 0; i < entries.length; i += 200) {
    const batch = entries.slice(i, i + 200);
    const written = await tx
      .insert(span)
      .values(batch.map((e) => e.row))
      .onConflictDoUpdate({
        target: [span.tenantId, span.projectId, span.environmentId, span.seq],
        set: refreshed,
      })
      .returning({ id: span.id, seq: span.seq });
    await replaceLists(tx, chain, batch, written);
  }
  return entries.length;
}
/** Columns a re-projection of a span event refreshes: all but its identity. */
const refreshed = Object.fromEntries(
  Object.entries(getTableColumns(span))
    .filter(
      ([key]) =>
        !["id", "tenantId", "projectId", "environmentId", "seq"].includes(key),
    )
    .map(([key, column]) => [key, sql.raw(`excluded."${column.name}"`)]),
);
/** A span ready to write: its row and the rows of its child tables. */
type Projected = { row: typeof span.$inferInsert } & Omit<SpanParts, "columns">;
/** Rows per insert of a child table. */
const CHILD_BATCH = 1000;
/** Inserts `rows` into `table` in slices. */
async function insertRows<T extends PgTable>(
  tx: TenantTx,
  table: T,
  rows: T["$inferInsert"][],
) {
  for (let i = 0; i < rows.length; i += CHILD_BATCH)
    await tx.insert(table).values(rows.slice(i, i + CHILD_BATCH));
}
/** Replaces the child rows (documents, artifacts, pairs, chunks, links, events) of the span rows that were written. */
async function replaceLists(
  tx: TenantTx,
  chain: LedgerContext,
  batch: Projected[],
  written: { id: number; seq: number }[],
) {
  if (!written.length) return;
  const bySeq = new Map(batch.map((e) => [e.row.seq, e]));
  const ids = written.map((w) => w.id);
  const rowsOf = <T extends object>(pick: (e: Projected) => T[]) =>
    written.flatMap((w) => {
      const entry = bySeq.get(w.seq);
      return (entry === undefined ? [] : pick(entry)).map((v) => ({
        ...chain,
        ...v,
        spanId: w.id,
      }));
    });
  await tx.delete(spanDocument).where(inArray(spanDocument.spanId, ids));
  await tx.delete(spanArtifactRef).where(inArray(spanArtifactRef.spanId, ids));
  await tx
    .delete(spanArtifactPair)
    .where(inArray(spanArtifactPair.spanId, ids));
  await tx.delete(spanChunk).where(inArray(spanChunk.spanId, ids));
  await tx.delete(spanLink).where(inArray(spanLink.spanId, ids));
  await tx.delete(spanEvent).where(inArray(spanEvent.spanId, ids));
  await insertRows(
    tx,
    spanDocument,
    rowsOf((e) => e.documents),
  );
  await insertRows(
    tx,
    spanArtifactRef,
    rowsOf((e) => e.artifactRefs),
  );
  await insertRows(
    tx,
    spanArtifactPair,
    rowsOf((e) => e.artifactPairs),
  );
  await insertRows(
    tx,
    spanChunk,
    rowsOf((e) => e.chunks),
  );
  await insertRows(
    tx,
    spanLink,
    rowsOf((e) => e.links),
  );
  await insertRows(
    tx,
    spanEvent,
    rowsOf((e) => e.events),
  );
}
/** Build the atomic append hook for a chain's projection and cursor. */
export function projectionHook(chain: LedgerContext): AppendHook {
  return async (tx, seqs, info: AppendInfo) => {
    await tx
      .insert(spanRebuildCursor)
      .values({
        ...chain,
        lastSeq: info.previousHeadSeq === 0 ? info.headSeq : 0,
        // A chain that starts here is written whole by this code.
        projectionTag: info.previousHeadSeq === 0 ? PROJECTION_TAG : null,
      })
      .onConflictDoNothing();
    // One statement that always matches the cursor row, so it holds the row lock and reads the
    // values under it (an update that matches nothing takes no lock). It moves `last_seq` only
    // from the old head (compare-and-set). A chain marked with another tag (a server of another
    // version wrote it) gets its tag dropped: rows this code projects may differ from that tag, so
    // the rebuild lists the chain again. A chain with the own tag, or none, keeps its tag.
    await tx
      .update(spanRebuildCursor)
      .set({
        lastSeq: sql`case when ${spanRebuildCursor.lastSeq} = ${info.previousHeadSeq} then ${info.headSeq}::bigint else ${spanRebuildCursor.lastSeq} end`,
        projectionTag: sql`case when ${spanRebuildCursor.projectionTag} is not null and ${spanRebuildCursor.projectionTag} <> ${PROJECTION_TAG} then null else ${spanRebuildCursor.projectionTag} end`,
        updatedAt: new Date(),
      })
      .where(chainCursor(chain));
    if (seqs.length) {
      const events: Event[] = [];
      for (let i = 0; i < seqs.length; i += 1000)
        events.push(
          ...(await tx
            .select()
            .from(evidenceEvent)
            .where(
              and(
                chainEvents(chain),
                inArray(evidenceEvent.seq, seqs.slice(i, i + 1000)),
              ),
            )),
        );
      await projectEvents(tx, chain, events);
    }
  };
}

// ---- Projection state and rebuild ----
/*
 * Lock order of everything that writes the span projection of a chain (take locks in this order,
 * never the other way round, or two of them can deadlock):
 *
 *   1. `evidence_chain_head` row (FOR UPDATE)
 *   2. `span_rebuild_cursor` row
 *   3. `span` rows and their child rows
 *
 * - Append (`appendSpans` + `projectionHook`): head, then the cursor (insert or compare-and-set),
 *   then its `span` rows.
 * - Purge step (`ctxflow_purge_step`): head, cursor, then it deletes the `span` rows.
 * - Rebuild batch (here): the last batch of a `last_seq` walk locks the head first; every batch
 *   then moves the cursor BEFORE it writes its `span` rows. The cursor row is created in a
 *   transaction of its own (`ensureCursor`), never inside a batch: a batch that inserted it and
 *   then waited for the head would block an append that holds the head and waits for that row.
 * - Erasure and the ledger retention sweep only touch `span` rows (step 3), so they cannot close a cycle.
 */

/** Restrict the chain head to a chain. */
const headOf = (c: LedgerContext) =>
  and(
    eq(evidenceChainHead.tenantId, c.tenantId),
    eq(evidenceChainHead.projectId, c.projectId),
    eq(evidenceChainHead.environmentId, c.environmentId),
  );

/**
 * Where the span projection of a chain stands against its ledger (the columns of
 * `span_rebuild_cursor`, see its schema comment, and the ledger head).
 */
export interface RebuildState {
  /** `seq` up to which every event has a `span` row (`0`: none, or no cursor). */
  lastSeq: number;
  /** `seq` of the ledger head (`0`: empty chain). */
  headSeq: number;
  /** Tag of the code the rows are written with (`null`: not known). */
  projectionTag: string | null;
  /** `seq` the running re-projection has reached (`null`: none is running). */
  rebuildSeq: number | null;
}

/** The part of the cursor that `startRebuild` compares with: what the plan of a chain saw. */
export type RebuildSeen = Pick<RebuildState, "projectionTag" | "rebuildSeq">;

/** The cursor and the ledger head of a chain, in one statement. Read only. */
async function rebuildState(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<RebuildState> {
  const [row] = await tx
    .select({
      headSeq: evidenceChainHead.seq,
      lastSeq: spanRebuildCursor.lastSeq,
      projectionTag: spanRebuildCursor.projectionTag,
      rebuildSeq: spanRebuildCursor.rebuildSeq,
    })
    .from(evidenceChainHead)
    .leftJoin(
      spanRebuildCursor,
      and(
        eq(spanRebuildCursor.tenantId, evidenceChainHead.tenantId),
        eq(spanRebuildCursor.projectId, evidenceChainHead.projectId),
        eq(spanRebuildCursor.environmentId, evidenceChainHead.environmentId),
      ),
    )
    .where(headOf(chain));
  return {
    headSeq: row?.headSeq ?? 0,
    lastSeq: row?.lastSeq ?? 0,
    projectionTag: row?.projectionTag ?? null,
    rebuildSeq: row?.rebuildSeq ?? null,
  };
}

/**
 * How a walk ends for this process: `done` (it moved the cursor to the end), `lost` (another run
 * with the same tag moved or cleared the cursor; that run owns the chain) or `reset` (the tag of
 * the cursor is not ours any more: the projection of the chain was invalidated, for example by an
 * append of another version, and the chain needs a new start).
 */
type RebuildEnd = "done" | "lost" | "reset";

/** What one batch of a rebuild did. */
interface RebuildBatch {
  /** Ledger events read (every kind). */
  events: number;
  /** `span` rows written (one per live span event). */
  spans: number;
  /** `seq` of the last event read; the cursor now stands here. */
  lastSeq: number;
}

/** Which cursor a rebuild walks: `last_seq` (catch up a chain that is behind) or `rebuild_seq` (project it all again). */
export type RebuildCursor = "last_seq" | "rebuild_seq";

/** Creates the cursor row when missing, in a transaction of its own before a walk (lock order above). */
async function ensureCursor(tx: TenantTx, chain: LedgerContext): Promise<void> {
  await tx.insert(spanRebuildCursor).values(chain).onConflictDoNothing();
}

/**
 * Starts the re-projection of a chain with the code `tag`: `rebuild_seq` goes to `0` and
 * `projection_tag` to `tag`. A walk that is already running for the same `tag` is left as it is
 * (it resumes); one for another tag starts again. `last_seq` is never touched, and the `span` rows
 * stay (and are served) until a batch writes them again.
 *
 * With `seen` (the state the caller planned from) the decision is made on the locked cursor row:
 * a row whose tag is not `tag` (or is null) was invalidated, so the chain starts; a row with `tag`
 * that is not as `seen` says another run has started or finished it, so it is left alone and the
 * result is `false` (a run that read the state before another run finished the chain cannot start
 * it from zero again). Without `seen` (an explicit `--all`) it forces the start and returns `true`.
 */
async function startRebuild(
  tx: TenantTx,
  chain: LedgerContext,
  tag: string,
  seen: RebuildSeen | null,
): Promise<boolean> {
  await ensureCursor(tx, chain);
  const [row] = await tx
    .select({
      tag: spanRebuildCursor.projectionTag,
      rebuildSeq: spanRebuildCursor.rebuildSeq,
    })
    .from(spanRebuildCursor)
    .where(chainCursor(chain))
    .for("update");
  const running = row?.tag === tag && row.rebuildSeq !== null;
  // A walk of this code is running: resume it, writing nothing (a planned start only if that is
  // the walk the plan saw).
  if (seen === null && running) return true;
  if (seen !== null && row?.tag === tag)
    return running && seen.projectionTag === tag && seen.rebuildSeq !== null;
  await tx
    .update(spanRebuildCursor)
    .set({ rebuildSeq: 0, projectionTag: tag, updatedAt: new Date() })
    .where(chainCursor(chain));
  return true;
}

/**
 * Records that the chain is written whole by the code `tag` (a catch-up that begins at the first
 * event does that, even if it is interrupted: the chain stays behind its head until it ends), so
 * no separate re-projection is left to do.
 */
async function markProjected(
  tx: TenantTx,
  chain: LedgerContext,
  tag: string,
): Promise<void> {
  await ensureCursor(tx, chain);
  await tx
    .update(spanRebuildCursor)
    .set({ projectionTag: tag, rebuildSeq: null, updatedAt: new Date() })
    .where(chainCursor(chain));
}

/**
 * Projects the next `size` ledger events after the cursor `which` in one transaction: reads the
 * ledger by `(chain, seq)`, moves the cursor with a compare-and-set, then writes only the rows of
 * those events. The last batch of a `last_seq` walk locks the chain head first, so `last_seq` ends
 * at the head even when an append commits meanwhile. A `rebuild_seq` batch reads the cursor row
 * with a row lock, so its decision comes from the row it then moves: another tag is `reset`, a
 * cleared cursor with our tag is `lost`, and a walk of other code cannot move it. Returns the
 * end of the walk for this process (`done`, `lost` or `reset`) instead of a batch.
 */
async function rebuildBatch(
  tx: TenantTx,
  chain: LedgerContext,
  size: number,
  which: RebuildCursor,
  tag: string,
): Promise<RebuildBatch | RebuildEnd> {
  const column =
    which === "last_seq"
      ? spanRebuildCursor.lastSeq
      : spanRebuildCursor.rebuildSeq;
  const cursorRow = tx
    .select({ seq: column, tag: spanRebuildCursor.projectionTag })
    .from(spanRebuildCursor)
    .where(chainCursor(chain));
  const [cursor] =
    which === "rebuild_seq" ? await cursorRow.for("update") : await cursorRow;
  if (!cursor) return "lost";
  if (which === "rebuild_seq" && cursor.tag !== tag) return "reset";
  if (cursor.seq === null) return "lost";
  const from = cursor.seq;
  const readEvents = () =>
    tx
      .select()
      .from(evidenceEvent)
      .where(and(chainEvents(chain), gt(evidenceEvent.seq, from)))
      .orderBy(asc(evidenceEvent.seq))
      .limit(size);
  let events = await readEvents();
  if (which === "last_seq" && events.length < size) {
    // The end of the ledger: an append that committed after the read above moved the head but not
    // `last_seq` (the hook only moves it from the old head). Lock the head, as an append does
    // (head first), and read again: no append can commit until this batch ends.
    await tx
      .select({ seq: evidenceChainHead.seq })
      .from(evidenceChainHead)
      .where(headOf(chain))
      .for("update");
    events = await readEvents();
  }
  const last = events.at(-1);
  if (!last && which === "last_seq") return "done";
  const moved = await tx
    .update(spanRebuildCursor)
    .set(
      which === "last_seq"
        ? { lastSeq: last?.seq ?? from, updatedAt: new Date() }
        : { rebuildSeq: last?.seq ?? null, updatedAt: new Date() },
    )
    .where(
      which === "last_seq"
        ? and(chainCursor(chain), eq(spanRebuildCursor.lastSeq, from))
        : and(
            chainCursor(chain),
            eq(spanRebuildCursor.rebuildSeq, from),
            eq(spanRebuildCursor.projectionTag, tag),
          ),
    )
    .returning({ environmentId: spanRebuildCursor.environmentId });
  if (moved.length === 0) return "lost";
  if (!last) return "done";
  const spans = await projectEvents(tx, chain, events);
  return { events: events.length, spans, lastSeq: last.seq };
}

// ---- Bounded reads (the transaction of `readTraceOf`) ----

/** Caps every statement of the transaction at 3 s (`statement_timeout`, local to it). */
export async function limitStatementTime(uow: Tx): Promise<void> {
  await dbOf(uow).execute(sql`set local statement_timeout = '3s'`);
}

/** The cursor and ledger head of a chain: where its span projection stands. Read only. */
export function projectionState(
  uow: Tx,
  chain: LedgerContext,
): Promise<RebuildState> {
  return rebuildState(dbOf(uow), chain);
}

// ---- The rebuild command ----

/** Most chains `pendingRebuildChains` counts; one more is listed to know that there are more. */
const PENDING_REBUILD_CAP = 1000;

/**
 * Chains whose projection tag is not the code's (`ctxflow_span_rebuild_chains`), up to
 * `PENDING_REBUILD_CAP`. One call to the function with a limit, through the request database
 * access (Node and Workers), no per-chain work.
 */
export async function pendingRebuildChains(): Promise<{
  pending: number;
  capped: boolean;
}> {
  const [row] = await useDb().execute<{ n: number }>(
    sql`select count(*)::int as n from ctxflow_span_rebuild_chains(${PROJECTION_TAG}, false, null, null, ${PENDING_REBUILD_CAP + 1})`,
  );
  const n = row?.n ?? 0;
  return {
    pending: Math.min(n, PENDING_REBUILD_CAP),
    capped: n > PENDING_REBUILD_CAP,
  };
}

/**
 * What the `span:rebuild` command does against the database, one transaction per call, each with
 * row-level security set to the chain and a statement timeout of `batchTimeout`.
 */
export interface RebuildSession {
  /** The chains the rebuild covers (`ctxflow_span_rebuild_chains`), outside any chain transaction. */
  chains(
    tag: string,
    all: boolean,
    project: string | null,
    environment: string | null,
    limit: number,
  ): Promise<LedgerContext[]>;
  state(chain: LedgerContext): Promise<RebuildState>;
  ensureCursor(chain: LedgerContext): Promise<void>;
  markProjected(chain: LedgerContext, tag: string): Promise<void>;
  startRebuild(
    chain: LedgerContext,
    tag: string,
    seen: RebuildSeen | null,
  ): Promise<boolean>;
  batch(
    chain: LedgerContext,
    size: number,
    which: RebuildCursor,
    tag: string,
  ): Promise<RebuildBatch | RebuildEnd>;
  close(): Promise<void>;
}

/**
 * Connects to `url` (the app role: row-level security applies to every query) for the rebuild
 * command. It does not use `useDb`: the command runs outside the server runtime.
 */
export function openRebuildSession(
  url: string,
  batchTimeout: string,
): RebuildSession {
  const client = postgres(url, { max: 2, onnotice: () => undefined });
  const db = drizzle(client, { schema });
  // Runs `fn` in a transaction where row-level security is set to the chain.
  const inChain = <T>(
    chain: LedgerContext,
    fn: (tx: TenantTx) => Promise<T>,
  ): Promise<T> =>
    db.transaction(async (tx) => {
      await tx.execute(
        sql`select set_config('app.tenant_id', ${chain.tenantId}, true), set_config('app.project_id', ${chain.projectId}, true), set_config('statement_timeout', ${batchTimeout}, true)`,
      );
      return fn(tx);
    });
  return {
    async chains(tag, all, project, environment, limit) {
      const rows = await db.execute<{
        tenant_id: string;
        project_id: string;
        environment_id: string;
      }>(
        sql`select * from ctxflow_span_rebuild_chains(${tag}, ${all}, ${project}, ${environment}, ${limit})`,
      );
      return rows.map((r) => ({
        tenantId: r.tenant_id,
        projectId: r.project_id,
        environmentId: r.environment_id,
      }));
    },
    state: (chain) => inChain(chain, (tx) => rebuildState(tx, chain)),
    ensureCursor: (chain) => inChain(chain, (tx) => ensureCursor(tx, chain)),
    markProjected: (chain, tag) =>
      inChain(chain, (tx) => markProjected(tx, chain, tag)),
    startRebuild: (chain, tag, seen) =>
      inChain(chain, (tx) => startRebuild(tx, chain, tag, seen)),
    batch: (chain, size, which, tag) =>
      inChain(chain, (tx) => rebuildBatch(tx, chain, size, which, tag)),
    close: () => client.end(),
  };
}
