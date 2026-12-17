/**
 * The record detail page: the writes of one record (the `data.write` spans that name it) newest
 * first, the steps around each write, the request it served and the turns that read it. One query
 * per section; the spans around a page of writes are read once, by trace, and the turn of each
 * span comes from `labelTrace`. Reads `span` and its child tables only and holds no content. Every
 * query pins the chain key.
 *
 * The call that caused a write (`call`) and the turn order (`turn.seq`) are not read from the
 * spans: the first needs the operation views of the tool reads, the second the order of a
 * conversation. Both are null.
 */
import { atOrAfterFloor } from "../db/ledger-floor";
import { validation } from "../errors";
import { sql } from "drizzle-orm";
import { z } from "zod";
import {
  MAX_RECORD_READS,
  type RecordDetail,
  type RecordSummary,
  type RecordDetailQuery,
  type RecordRead,
  type RecordWrite,
  type RecordWriteOrigin,
  type RecordWriteStep,
} from "#shared/record-detail";
import type { LedgerContext } from "../ledger";
import { dbOf, type Tx } from "../utils/tenant";
import { spanLinkOf } from "../trace/refs";
import { decodeTimeCursor, encodeTimeCursor } from "../utils/page";
import { keysetAfter } from "../utils/page.repo";
import { chainFilter, spanChainFilter, latestSpan } from "../trace/trace.repo";
import { isoSql, recordWrites } from "./index-events.repo";
import { MAX_TRACES_PER_LOAD, labelTraces } from "./trace-labels.repo";
import { turnRefOf } from "./refs.repo";
import { inList } from "./slice.repo";

/** Ancestors the walk follows at most (a guard, not a limit anyone reaches). */
const MAX_DEPTH = 64;
/** Steps listed under one write at most. */
const MAX_STEPS_BELOW = 20;

const writeRow = z.object({
  version: z.string().nullable(),
  writer: z.string(),
  written_at: z.string(),
  trace_id: z.string(),
  span_id: z.string(),
  at: z.string(),
  id: z.coerce.number(),
  pos: z.number().int(),
});

const summaryRow = z.object({
  writes: z.number().int(),
  last_version: z.string().nullable(),
  last_written_at: z.string().nullable(),
});

const readRow = z.object({
  total: z.number().int(),
  trace_id: z.string(),
  span_id: z.string(),
  tool_name: z.string().nullable(),
  started_at: z.string().nullable(),
  version: z.string().nullable(),
});

/** The columns of a span the page reads around a write. */
const aroundRow = z.object({
  trace_id: z.string(),
  span_id: z.string(),
  parent_span_id: z.string().nullable(),
  name: z.string(),
  kind: z.string(),
  status: z.string(),
  started_at: z.string().nullable(),
  seq: z.coerce.number(),
  step_name: z.string().nullable(),
  step_kind: z.string().nullable(),
  step_attempt: z.number().int().nullable(),
  tool_name: z.string().nullable(),
  service_name: z.string().nullable(),
  app_protocol: z.string().nullable(),
  app_operation: z.string().nullable(),
  app_target: z.string().nullable(),
  app_status_code: z.number().int().nullable(),
});
type Around = z.infer<typeof aroundRow>;

/** A step of the pipeline (a ctxflow step: it has a name and no other kind than `generic`). */
const isStep = (s: Around): boolean =>
  s.step_name !== null && (s.step_kind === null || s.step_kind === "generic");

/** The latest version of every span of `traceIds`, with the columns the page needs, by trace. */
async function readAround(
  tx: Tx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Map<string, Map<string, Around>>> {
  const out = new Map<string, Map<string, Around>>();
  if (traceIds.length === 0) return out;
  const rows = await dbOf(tx).execute(sql`
    select distinct on (s.trace_id, s.span_id) s.trace_id, s.span_id, s.parent_span_id, s.name,
           s.kind, s.status, ${isoSql("s.started_at")} as started_at, s.seq, s.step_name, s.step_kind,
           s.step_attempt, s.tool_name, s.service_name, s.app_protocol, s.app_operation,
           s.app_target, s.app_status_code
    from span s
    where ${spanChainFilter("s", chain)} and s.trace_id in ${inList(traceIds)}
    order by s.trace_id, s.span_id, s.seq desc`);
  for (const r of rows.map((x) => aroundRow.parse(x))) {
    const byId = out.get(r.trace_id) ?? new Map<string, Around>();
    byId.set(r.span_id, r);
    out.set(r.trace_id, byId);
  }
  return out;
}

/** The ancestors of a span, nearest first. */
function ancestorsOf(spans: Map<string, Around>, spanId: string): Around[] {
  const out: Around[] = [];
  let at = spans.get(spanId)?.parent_span_id ?? null;
  while (at !== null && out.length < MAX_DEPTH) {
    const parent = spans.get(at);
    if (parent === undefined) break;
    out.push(parent);
    at = parent.parent_span_id;
  }
  return out;
}

const stepOf = (environmentId: string, s: Around): RecordWriteStep => ({
  name: s.step_name ?? s.name,
  status: s.status === "error" ? "failed" : "ok",
  attempt: s.step_attempt,
  span: spanLinkOf(environmentId, s.trace_id, s.span_id),
});

/** The request a write served, from its nearest SERVER ancestor with an HTTP method or an MCP `tools/call`. */
function originOf(
  environmentId: string,
  ancestors: Around[],
  callDepth: number | undefined,
): RecordWriteOrigin | null {
  const index = ancestors.findIndex(
    (a) =>
      a.kind === "server" &&
      (a.app_protocol === "http" ||
        (a.app_protocol === "mcp" && a.app_operation === "tools/call")),
  );
  const found = ancestors[index];
  if (found === undefined) return null;
  const base = {
    service: found.service_name,
    failed: found.status === "error",
    outsideCall: callDepth === undefined || index + 1 > callDepth,
    span: spanLinkOf(environmentId, found.trace_id, found.span_id),
  };
  return found.app_protocol === "http"
    ? {
        ...base,
        protocol: "http",
        method: found.app_operation ?? "",
        target: found.app_target,
        statusCode: found.app_status_code,
      }
    : {
        ...base,
        protocol: "mcp",
        method: found.app_operation ?? "tools/call",
        target: found.app_target,
        statusCode: null,
      };
}

/** The turn of a span in a trace and the nearest tool above it, from `labelTrace`. */
async function turnsOf(
  tx: Tx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Map<string, Awaited<ReturnType<typeof labelTraces>>>> {
  const out = new Map<string, Awaited<ReturnType<typeof labelTraces>>>();
  for (let i = 0; i < traceIds.length; i += MAX_TRACES_PER_LOAD) {
    const part = traceIds.slice(i, i + MAX_TRACES_PER_LOAD);
    out.set(part.join(","), await labelTraces(tx, chain, part));
  }
  return out;
}

/** The keyset position of a writes page: the write time as Postgres prints it (microseconds), the span row and its ref. */
function decodeWritesCursor(cursor: string): {
  time: string;
  id: number;
  pos: number;
} {
  const { time, key } = decodeTimeCursor(cursor);
  const [id, pos] = typeof key === "string" ? key.split(".").map(Number) : [];
  if (
    id === undefined ||
    pos === undefined ||
    !Number.isSafeInteger(id) ||
    id <= 0 ||
    !Number.isSafeInteger(pos) ||
    pos < 0
  ) {
    throw validation([], "Invalid cursor");
  }
  return { time, id, pos };
}

/** The facts of the record and the turns that read it (first page only). */
async function readSummary(
  tx: Tx,
  chain: LedgerContext,
  sourceId: string,
  source: string | null,
): Promise<{
  head: z.infer<typeof summaryRow>;
  reads: z.infer<typeof readRow>[];
}> {
  const [summary, readRows] = await Promise.all([
    dbOf(tx).execute(sql`
      select count(*)::int as writes,
             (array_agg(se.version order by se.observed_at desc, se.id desc, se.pos desc))[1] as last_version,
             ${isoSql("max(se.observed_at)")} as last_written_at
      from (${recordWrites(chain, { sourceId })}) se
      where se.data_source is not distinct from ${source}::text`),
    dbOf(tx).execute(sql`
      select (count(*) over ())::int as total, s.trace_id, s.span_id, s.tool_name,
             ${isoSql("s.started_at")} as started_at,
             nullif(d.declared ->> 'ctxflow.source_version', '') as version
      from span_document d join span s on s.id = d.span_id
      where ${chainFilter("d", chain)} and ${atOrAfterFloor("s", chain)} and d.kind = 'record' and d.item_ref = ${sourceId}
        and nullif(d.declared ->> 'ctxflow.data.source', '') is not distinct from ${source}::text
        and ${latestSpan("s", chain)}
      order by s.started_at desc nulls last, s.seq desc
      limit ${MAX_RECORD_READS}`),
  ]);
  return {
    head: summaryRow.parse(summary[0]),
    reads: readRows.map((r) => readRow.parse(r)),
  };
}

/**
 * One record by its data source (`""` for none) and id: a page of its writes newest first and,
 * on the first page only, its latest facts and the turns that read it. `null` when nothing wrote
 * or read it (first page). The writes are paged by keyset on (time, span row, position): the
 * writes of the record are narrowed by `span_artifact_ref_artifact_idx`, then sorted and cut.
 */
export async function readRecordDetail(
  tx: Tx,
  chain: LedgerContext,
  query: RecordDetailQuery,
): Promise<RecordDetail | null> {
  const after =
    query.cursor === undefined ? null : decodeWritesCursor(query.cursor);
  const source = query.source === "" ? null : query.source;
  const sourceId = source === null ? query.id : `${source}/${query.id}`;
  const afterSql =
    after === null
      ? sql``
      : sql`and ${keysetAfter(
          [sql`se.observed_at`, sql`se.id`, sql`se.pos`],
          [
            sql`${after.time}::timestamptz`,
            sql`${after.id}`,
            sql`${after.pos}`,
          ],
          "desc",
        )}`;
  const [writeRows, first] = await Promise.all([
    dbOf(tx).execute(sql`
      select se.version, se.source_name as writer, ${isoSql("se.observed_at")} as written_at,
             se.trace_id, se.span_id, se.observed_at::text as at, se.id, se.pos
      from (${recordWrites(chain, { sourceId })}) se
      where se.data_source is not distinct from ${source}::text ${afterSql}
      order by se.observed_at desc, se.id desc, se.pos desc
      limit ${query.limit + 1}`),
    after === null
      ? readSummary(tx, chain, sourceId, source)
      : Promise.resolve(null),
  ]);
  if (first !== null && first.head.writes === 0 && first.reads.length === 0) {
    return null;
  }
  const head = first?.head ?? null;
  const reads = first?.reads ?? [];

  const rows = writeRows.map((r) => writeRow.parse(r));
  const page = rows.slice(0, query.limit);
  const traceIds = [
    ...new Set([
      ...page.map((w) => w.trace_id),
      ...reads.map((r) => r.trace_id),
    ]),
  ];
  const [around, labeled] = await Promise.all([
    readAround(tx, chain, traceIds),
    turnsOf(tx, chain, traceIds),
  ]);
  const labels = (traceId: string) => {
    for (const map of labeled.values()) {
      const trace = map.get(traceId);
      if (trace !== undefined) return trace;
    }
    return undefined;
  };
  const turnOf = (traceId: string, spanId: string) => {
    const trace = labels(traceId);
    const turnSpan = trace?.labels.spans.get(spanId)?.turn.value ?? null;
    const found = trace?.labels.turns.find((t) => t.turnSpanId === turnSpan);
    return found === undefined
      ? null
      : {
          ref: turnRefOf({ traceId, spanId: found.turnSpanId }),
          startedAt: found.startedAt,
        };
  };
  const items: RecordWrite[] = page.map((w) => {
    const spans = around.get(w.trace_id) ?? new Map<string, Around>();
    const ancestors = ancestorsOf(spans, w.span_id);
    const self = spans.get(w.span_id);
    let status: "failed" | "ok" | null = null;
    if (self !== undefined) status = self.status === "error" ? "failed" : "ok";
    const turn = turnOf(w.trace_id, w.span_id);
    const tool = ancestors.find((a) => a.tool_name !== null)?.tool_name ?? null;
    const stepsAbove = ancestors.filter(isStep);
    const stepsBelow = [...spans.values()]
      .filter((s) => s.parent_span_id === w.span_id && isStep(s))
      .sort(
        (a, b) =>
          (a.started_at ?? "").localeCompare(b.started_at ?? "") ||
          a.seq - b.seq,
      )
      .slice(0, MAX_STEPS_BELOW);
    return {
      version: w.version,
      writtenAt: w.written_at,
      writer: w.writer,
      status,
      span: spanLinkOf(chain.environmentId, w.trace_id, w.span_id),
      turn: turn === null ? null : { ref: turn.ref, seq: null, tool },
      // The page shows the outermost step first.
      stepsAbove: stepsAbove
        .reverse()
        .map((s) => stepOf(chain.environmentId, s)),
      stepsBelow: stepsBelow.map((s) => stepOf(chain.environmentId, s)),
      call: null,
      origin: originOf(chain.environmentId, ancestors, undefined),
    };
  });
  const recentReads: RecordRead[] = reads.flatMap((r) => {
    const turn = turnOf(r.trace_id, r.span_id);
    const readAt = turn?.startedAt ?? r.started_at;
    return turn === null || readAt === null
      ? []
      : [
          {
            turnRef: turn.ref,
            turnSeq: null,
            tool: r.tool_name ?? "",
            readAt: new Date(readAt).toISOString(),
            version: r.version,
          },
        ];
  });
  const last = page[page.length - 1];
  const summary: RecordSummary | null =
    head === null
      ? null
      : {
          latestVersion: head.last_version,
          lastWrittenAt: head.last_written_at,
          lastReadAt: recentReads[0]?.readAt ?? null,
          writeCount: head.writes,
          reads: { total: reads[0]?.total ?? 0, items: recentReads },
        };
  return {
    environmentId: chain.environmentId,
    sourceId,
    source: query.source,
    id: query.id,
    summary,
    versions: {
      items,
      nextCursor:
        rows.length > query.limit && last !== undefined
          ? encodeTimeCursor(last.at, `${last.id}.${last.pos}`)
          : null,
    },
  };
}
