/**
 * The record detail page: the writes of one record (`record` source events) newest first, the steps
 * around each write, the call that caused it, the request it served and the turns that read it. One
 * query per section; the steps, the call and the request of a page of writes are read for all of
 * them at once. Reads derived tables only and holds no content. Every query pins the chain key.
 */
import { and, inArray, sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import {
  MAX_RECORD_READS,
  type RecordDetail,
  type RecordDetailQuery,
  type RecordRead,
  type RecordWrite,
  type RecordWriteOrigin,
  type RecordWriteStep,
} from "#shared/record-detail";
import { callOperation } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { spanLinkOf } from "../trace/refs";
import { chainFilter, nextOffsetCursor, offsetPosition } from "./data-views";
import { inChain } from "./slice";
import { operationViews } from "./turn-operations";

/** Steps above a write the walk follows at most (a guard, not a limit anyone reaches). */
const MAX_STEP_DEPTH = 32;
/** Span ancestors the search for the causing call follows at most. */
const MAX_SPAN_DEPTH = 64;
/** Steps listed under one write at most. */
const MAX_STEPS_BELOW = 20;

const ISO = (column: string): SQL =>
  sql`to_char(${sql.raw(column)} at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`;

const writeRow = z.object({
  version: z.string().nullable(),
  writer: z.string(),
  written_at: z.string(),
  trace_id: z.string().nullable(),
  span_id: z.string().nullable(),
  turn_ref: z.string().nullable(),
  turn_seq: z.number().int().nullable(),
  tool_name: z.string().nullable(),
});

const summaryRow = z.object({
  writes: z.number().int(),
  last_version: z.string().nullable(),
  last_written_at: z.string().nullable(),
});

const readRow = z.object({
  total: z.number().int(),
  turn_ref: z.string(),
  turn_seq: z.number().int().nullable(),
  tool_name: z.string(),
  read_at: z.string(),
});

const stepRow = z.object({
  idx: z.number().int(),
  rel: z.enum(["self", "above", "below"]),
  depth: z.number().int(),
  trace_id: z.string(),
  span_id: z.string(),
  name: z.string(),
  status: z.enum(["ok", "failed"]),
  attempt: z.number().int().nullable(),
});

const ancestorRow = z.object({
  idx: z.number().int(),
  rel: z.enum(["call", "origin"]),
  depth: z.number().int(),
  call_id: z.coerce.number().int().nullable(),
  span_id: z.string(),
  service_name: z.string().nullable(),
  app_protocol: z.string().nullable(),
  app_operation: z.string().nullable(),
  app_target: z.string().nullable(),
  app_status_code: z.number().int().nullable(),
  status: z.string(),
});
type AncestorRow = z.infer<typeof ancestorRow>;

/** A page of writes as a `values` list: (index, trace, span), for the two joins below. */
function writeKeys(
  rows: readonly { trace_id: string | null; span_id: string | null }[],
): SQL | null {
  const keyed = rows.flatMap((r, i) =>
    r.trace_id === null || r.span_id === null
      ? []
      : [sql`(${i}::int, ${r.trace_id}::text, ${r.span_id}::text)`],
  );
  return keyed.length === 0 ? null : sql.join(keyed, sql`, `);
}

/**
 * The step rows of a page of writes in one query: the `data.write` step itself (`self`: its
 * outcome), the steps above it by `parent_span_ref` (`above`, nearest first) and the steps directly
 * under it (`below`).
 */
async function readSteps(
  tx: TenantTx,
  chain: LedgerContext,
  keys: SQL,
): Promise<z.infer<typeof stepRow>[]> {
  const rows = await tx.execute(sql`
    with recursive w(idx, trace_id, span_id) as (values ${keys}),
    up as (
      select w.idx, 0 as depth, s.trace_ref, s.span_ref, s.parent_span_ref, s.name, s.status, s.attempt
      from w join step s on ${chainFilter("s", chain)}
        and s.trace_ref = w.trace_id and s.span_ref = w.span_id
      union all
      select u.idx, u.depth + 1, s.trace_ref, s.span_ref, s.parent_span_ref, s.name, s.status, s.attempt
      from up u join step s on ${chainFilter("s", chain)}
        and s.trace_ref = u.trace_ref and s.span_ref = u.parent_span_ref
      where u.depth < ${MAX_STEP_DEPTH}
    ), below as (
      select w.idx, s.trace_ref, s.span_ref, s.name, s.status, s.attempt, s.started_at,
             row_number() over (partition by w.idx order by s.started_at, s.id) as rn
      from w join step s on ${chainFilter("s", chain)}
        and s.trace_ref = w.trace_id and s.parent_span_ref = w.span_id
    )
    select idx, case when depth = 0 then 'self' else 'above' end as rel, depth,
           trace_ref as trace_id, span_ref as span_id, name, status, attempt
    from up
    union all
    select idx, 'below', 0, trace_ref, span_ref, name, status, attempt
    from below where rn <= ${MAX_STEPS_BELOW}
    order by idx, rel, depth desc`);
  return rows.map((r) => stepRow.parse(r));
}

/** What the span ancestors of a page of writes show: the nearest call and the nearest request. */
interface Ancestry {
  calls: Map<number, { row: typeof callOperation.$inferSelect; depth: number }>;
  origins: Map<number, AncestorRow>;
}

/** A row `p` of `span` counts only when it is the latest receipt of its span (the table keeps one row per received event). */
const LATEST_P = sql`not exists (select 1 from span l where l.tenant_id = p.tenant_id and l.project_id = p.project_id and l.environment_id = p.environment_id and l.trace_id = p.trace_id and l.span_id = p.span_id and l.seq > p.seq)`;

/**
 * The span ancestors of each write span (`span`, by parent id, the latest receipt) in one walk, and from them
 * the nearest call (the HTTP, database or MCP operation with the smallest distance; the transport
 * rows folded under a model or MCP call are not calls of their own) and the nearest incoming request
 * (a SERVER span with an HTTP method, or the server span of an MCP `tools/call`).
 */
async function readAncestry(
  tx: TenantTx,
  chain: LedgerContext,
  keys: SQL,
): Promise<Ancestry> {
  const found = (
    await tx.execute(sql`
      with recursive w(idx, trace_id, span_id) as (values ${keys}),
      anc as (
        select w.idx, w.trace_id, p.parent_span_id as span_id, 1 as depth
        from w join span p on ${chainFilter("p", chain)} and ${LATEST_P}
          and p.trace_id = w.trace_id and p.span_id = w.span_id
        where p.parent_span_id is not null
        union all
        select a.idx, a.trace_id, p.parent_span_id, a.depth + 1
        from anc a join span p on ${chainFilter("p", chain)} and ${LATEST_P}
          and p.trace_id = a.trace_id and p.span_id = a.span_id
        where p.parent_span_id is not null and a.depth < ${MAX_SPAN_DEPTH}
      ), calls as (
        select distinct on (a.idx) a.idx, 'call' as rel, a.depth, co.id as call_id, a.span_id,
               null::text as service_name, null::text as app_protocol, null::text as app_operation,
               null::text as app_target, null::int as app_status_code,
               '' as status
        from anc a join call_operation co on ${chainFilter("co", chain)}
          and co.trace_ref = a.trace_id and co.span_ref = a.span_id
          and not co.model_transport and not co.mcp_transport
        order by a.idx, a.depth, co.id
      ), origins as (
        select distinct on (a.idx) a.idx, 'origin' as rel, a.depth, null::bigint as call_id,
               a.span_id, p.service_name, p.app_protocol, p.app_operation,
               p.app_target, p.app_status_code, p.status
        from anc a join span p on ${chainFilter("p", chain)} and ${LATEST_P}
          and p.trace_id = a.trace_id and p.span_id = a.span_id
        where p.kind = 'server'
          and (p.app_protocol = 'http' or (p.app_protocol = 'mcp' and p.app_operation = 'tools/call'))
        order by a.idx, a.depth
      )
      select * from calls union all select * from origins`)
  ).map((r) => ancestorRow.parse(r));
  const callIds = found.flatMap((r) => (r.call_id === null ? [] : [r.call_id]));
  const rows =
    callIds.length === 0
      ? []
      : await tx
          .select()
          .from(callOperation)
          .where(
            and(
              ...inChain(callOperation, chain),
              inArray(callOperation.id, callIds),
            ),
          );
  const byId = new Map(rows.map((r) => [r.id, r]));
  const calls: Ancestry["calls"] = new Map();
  const origins: Ancestry["origins"] = new Map();
  for (const r of found) {
    if (r.rel === "origin") origins.set(r.idx, r);
    const row = r.call_id === null ? undefined : byId.get(r.call_id);
    if (row !== undefined) calls.set(r.idx, { row, depth: r.depth });
  }
  return { calls, origins };
}

/** The request a write served, from its nearest SERVER ancestor; `outsideCall` against the call's distance. */
function originOf(
  environmentId: string,
  traceId: string,
  r: AncestorRow,
  callDepth: number | undefined,
): RecordWriteOrigin {
  const base = {
    service: r.service_name,
    failed: r.status === "error",
    outsideCall: callDepth === undefined || r.depth > callDepth,
    span: spanLinkOf(environmentId, traceId, r.span_id),
  };
  return r.app_protocol === "http"
    ? {
        ...base,
        protocol: "http",
        method: r.app_operation ?? "",
        target: r.app_target,
        statusCode: r.app_status_code,
      }
    : {
        ...base,
        protocol: "mcp",
        method: r.app_operation ?? "tools/call",
        target: r.app_target,
        statusCode: null,
      };
}

const stepOf = (
  environmentId: string,
  r: z.infer<typeof stepRow>,
): RecordWriteStep => ({
  name: r.name,
  status: r.status,
  attempt: r.attempt,
  span: spanLinkOf(environmentId, r.trace_id, r.span_id),
});

/**
 * One record by its data source (`""` for none) and id: its latest facts, a page of its writes
 * newest first and the turns that read it. `null` when nothing wrote or read it.
 */
export async function readRecordDetail(
  tx: TenantTx,
  chain: LedgerContext,
  query: RecordDetailQuery,
): Promise<RecordDetail | null> {
  const { asOf, offset } = offsetPosition(query.cursor);
  const asOfIso = asOf.toISOString();
  const source = query.source === "" ? null : query.source;
  const sourceId = source === null ? query.id : `${source}/${query.id}`;
  const occurred = sql`coalesce(t.started_at, t.ended_at, t.created_at)`;
  const [summary, writes, reads] = await Promise.all([
    tx.execute(sql`
      select count(*)::int as writes,
             (array_agg(se.version order by se.observed_at desc, se.id desc))[1] as last_version,
             ${ISO("max(se.observed_at)")} as last_written_at
      from source_event se
      where ${chainFilter("se", chain)} and se.kind = 'record'
        and se.source_id = ${sourceId} and se.data_source is not distinct from ${source}::text`),
    tx.execute(sql`
      select se.version, se.source_name as writer, ${ISO("se.observed_at")} as written_at,
             se.trace_ref as trace_id, se.span_ref as span_id,
             t.ref as turn_ref, t.seq as turn_seq, tc.tool_name
      from source_event se
      left join turn t on ${chainFilter("t", chain)} and t.trace_id = se.trace_ref
      left join tool_call tc on ${chainFilter("tc", chain)} and tc.turn_id = t.id
        and tc.span_ref = se.tool_span_ref
      where ${chainFilter("se", chain)} and se.kind = 'record'
        and se.source_id = ${sourceId} and se.data_source is not distinct from ${source}::text
        and se.created_at <= ${asOfIso}::timestamptz
      order by se.observed_at desc, se.id desc
      offset ${offset} limit ${query.limit + 1}`),
    tx.execute(sql`
      select (count(*) over ())::int as total, t.ref as turn_ref, t.seq as turn_seq,
             tc.tool_name, ${ISO("coalesce(t.started_at, t.ended_at, t.created_at)")} as read_at
      from context_item ci
      join tool_call tc on tc.id = ci.tool_call_id
      join turn t on t.id = tc.turn_id
      where ${chainFilter("ci", chain)} and ci.kind = 'record' and ci.item_ref = ${sourceId}
        and ci.declared_c1 ->> 'ctxflow.data.source' is not distinct from ${source}::text
      order by ${occurred} desc, ci.id desc
      limit ${MAX_RECORD_READS}`),
  ]);
  const head = summaryRow.parse(summary[0]);
  const readRows = reads.map((r) => readRow.parse(r));
  if (head.writes === 0 && readRows.length === 0) return null;

  const rows = writes.map((r) => writeRow.parse(r));
  const page = rows.slice(0, query.limit);
  const keys = writeKeys(page);
  const [steps, ancestry] =
    keys === null
      ? [[], { calls: new Map(), origins: new Map() } satisfies Ancestry]
      : await Promise.all([
          readSteps(tx, chain, keys),
          readAncestry(tx, chain, keys),
        ]);
  const items: RecordWrite[] = page.map((w, i) => {
    const mine = steps.filter((s) => s.idx === i);
    const self = mine.find((s) => s.rel === "self");
    const call = ancestry.calls.get(i);
    const origin = ancestry.origins.get(i);
    return {
      version: w.version,
      writtenAt: w.written_at,
      writer: w.writer,
      status: self?.status ?? null,
      span:
        w.trace_id === null || w.span_id === null
          ? null
          : spanLinkOf(chain.environmentId, w.trace_id, w.span_id),
      turn:
        w.turn_ref === null
          ? null
          : { ref: w.turn_ref, seq: w.turn_seq, tool: w.tool_name },
      // `above` rows come nearest first from the walk; the page shows the outermost first.
      stepsAbove: mine
        .filter((s) => s.rel === "above")
        .sort((a, b) => b.depth - a.depth)
        .map((s) => stepOf(chain.environmentId, s)),
      stepsBelow: mine
        .filter((s) => s.rel === "below")
        .map((s) => stepOf(chain.environmentId, s)),
      call:
        call === undefined
          ? null
          : (operationViews([call.row])[0]?.view ?? null),
      origin:
        origin === undefined || w.trace_id === null
          ? null
          : originOf(chain.environmentId, w.trace_id, origin, call?.depth),
    };
  });
  const recentReads: RecordRead[] = readRows.map((r) => ({
    turnRef: r.turn_ref,
    turnSeq: r.turn_seq,
    tool: r.tool_name,
    readAt: r.read_at,
  }));
  return {
    environmentId: chain.environmentId,
    sourceId,
    source: query.source,
    id: query.id,
    latestVersion: head.last_version,
    lastWrittenAt: head.last_written_at,
    lastReadAt: recentReads[0]?.readAt ?? null,
    writeCount: head.writes,
    versions: {
      items,
      nextCursor: nextOffsetCursor(rows.length, query.limit, offset, asOf),
    },
    reads: { total: readRows[0]?.total ?? 0, items: recentReads },
  };
}
