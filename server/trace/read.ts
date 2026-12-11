import { createHash } from "node:crypto";
import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import type {
  SpansQuery,
  SpanSort,
  TraceSort,
  TracesQuery,
  TraceWindow,
  SpanSummary,
  TraceLinks,
} from "#shared/trace-read";
import { conversationRefOf, turnRefOf } from "../analytics/refs";
import { labelTraces } from "../analytics/trace-labels";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { spanLinkOf } from "./refs";
import { latestVersionOf } from "./sql";

/**
 * Longest window accepted with a sort that no index narrows. Only `newest` and `oldest` follow the
 * received-time index; every other sort (`duration_*`, `name_*`, `service_*`, `status_*` and the
 * trace sorts `spans_*` and `errors_*`) reads and sorts every row of the window: 33 s for 31 days on
 * 1M spans (duration), 16.5 s for traces by name on 5M. One day stays under a second. Refused with
 * the code `sort_window_too_long`; lift it only when an index serves the sort.
 */
const MAX_UNINDEXED_SORT_WINDOW_MS = 86400000;
const INDEXED_SORTS: readonly string[] = ["newest", "oldest"];
const bad = () =>
  createError({ statusCode: 400, statusMessage: "Invalid trace query" });
const refSchema = z.string().regex(/^[A-Za-z0-9_-]{22}$/);
const windowSchema = z
  .object({
    from: z.string().datetime({ offset: true }),
    to: z.string().datetime({ offset: true }),
  })
  .strict();
const legacySchema = z
  .object({
    v: z.literal(1),
    environmentId: z.string(),
    type: z.enum(["span", "trace"]),
    window: windowSchema,
    filters: z.string(),
    sort: z.enum(["newest", "oldest", "duration_desc"]),
    value: z.union([z.string(), z.number().finite(), z.null()]),
    ref: refSchema,
  })
  .strict();
const keySchema = z.discriminatedUnion("kind", [
  z
    .object({
      kind: z.literal("timestamp"),
      value: z.string().datetime({ offset: true }),
    })
    .strict(),
  z
    .object({
      kind: z.literal("number"),
      value: z.number().finite().nullable(),
    })
    .strict(),
  z
    .object({
      kind: z.literal("status"),
      value: z.enum(["error", "ok", "unset"]),
    })
    .strict(),
  z
    .object({
      kind: z.literal("text"),
      fingerprint: z
        .string()
        .regex(/^[0-9a-f]{64}$/)
        .nullable(),
    })
    .strict(),
]);
const v2Schema = z
  .object({
    v: z.literal(2),
    environmentId: z.string(),
    type: z.enum(["span", "trace"]),
    window: windowSchema,
    filterDigest: z.string().regex(/^[0-9a-f]{64}$/),
    sort: z.string(),
    key: keySchema,
    traceRef: refSchema,
    spanRef: refSchema.optional(),
  })
  .strict();
type Key = z.infer<typeof keySchema>;
type Sort = SpansQuery["sort"] | TracesQuery["sort"];
const hash = (value: string) =>
  createHash("sha256").update(value).digest("hex");
function kind(sort: Sort): Key["kind"] {
  if (sort === "newest" || sort === "oldest") return "timestamp";
  if (sort.startsWith("name_") || sort.startsWith("service_")) return "text";
  if (sort.startsWith("status_")) return "status";
  return "number";
}
function digest(type: "span" | "trace", query: SpansQuery | TracesQuery) {
  return hash(
    JSON.stringify([
      type,
      query.q ?? null,
      query.service ?? null,
      query.status ?? null,
      query.traceId ?? null,
      ("spanId" in query ? query.spanId : undefined) ?? null,
    ]),
  );
}
function parseCursor(
  cursor: string | undefined,
  chain: LedgerContext,
  query: SpansQuery | TracesQuery,
  type: "span" | "trace",
) {
  const filters = Object.fromEntries(
    Object.entries(query).filter(
      ([key]) => !["cursor", "from", "to", "limit"].includes(key),
    ),
  );
  const binding = JSON.stringify(filters);
  let parsed:
    z.infer<typeof legacySchema> | z.infer<typeof v2Schema> | undefined;
  if (cursor) {
    try {
      if (!/^[A-Za-z0-9_-]+$/.test(cursor)) throw bad();
      const raw: unknown = JSON.parse(
        Buffer.from(cursor, "base64url").toString("utf8"),
      );
      parsed = z.union([legacySchema, v2Schema]).parse(raw);
    } catch {
      throw bad();
    }
    if (
      parsed.environmentId !== chain.environmentId ||
      parsed.type !== type ||
      parsed.sort !== query.sort
    )
      throw bad();
    validateBinding(parsed, binding, query, type);
  }
  return parsed;
}
function validateBinding(
  parsed: z.infer<typeof legacySchema> | z.infer<typeof v2Schema>,
  binding: string,
  query: SpansQuery | TracesQuery,
  type: "span" | "trace",
) {
  if (parsed.v === 1) {
    const validValue =
      parsed.sort === "duration_desc"
        ? parsed.value === null || typeof parsed.value === "number"
        : typeof parsed.value === "string" &&
          Number.isFinite(Date.parse(parsed.value));
    if (parsed.filters !== binding || !validValue) throw bad();
  } else if (
    parsed.filterDigest !== digest(type, query) ||
    parsed.key.kind !== kind(query.sort) ||
    (type === "span") !== Boolean(parsed.spanRef)
  )
    throw bad();
}
/** Validate and resolve cursor before maintenance. */
export async function prepareTraceQuery(
  tx: TenantTx,
  chain: LedgerContext,
  query: SpansQuery | TracesQuery,
  type: "span" | "trace",
) {
  const { from, to, limit } = query;
  const parsed = parseCursor(query.cursor, chain, query, type);
  const now = new Date();
  const window: TraceWindow = {
    from: from
      ? new Date(from).toISOString()
      : (parsed?.window.from ??
        new Date(now.getTime() - 86400000).toISOString()),
    to: to
      ? new Date(to).toISOString()
      : (parsed?.window.to ?? now.toISOString()),
  };
  if (
    parsed &&
    (window.from !== parsed.window.from || window.to !== parsed.window.to)
  )
    throw bad();
  const delta = Date.parse(window.to) - Date.parse(window.from);
  if (!Number.isFinite(delta) || delta <= 0 || delta > 31 * 86400000)
    throw bad();
  if (
    !INDEXED_SORTS.includes(query.sort) &&
    delta > MAX_UNINDEXED_SORT_WINDOW_MS
  )
    throw createError({
      statusCode: 400,
      statusMessage: "This sort needs a window of at most 1 day",
      data: { code: "sort_window_too_long" },
    });
  const { value, ref } = await resolveAnchor(
    tx,
    chain,
    query,
    type,
    window,
    parsed,
  );
  return { window, limit, value, ref, filterDigest: digest(type, query) };
}
async function resolveAnchor(
  tx: TenantTx,
  chain: LedgerContext,
  query: SpansQuery | TracesQuery,
  type: "span" | "trace",
  window: TraceWindow,
  parsed: ReturnType<typeof parseCursor>,
) {
  let value: string | number | null | undefined;
  let ref: string | undefined;
  if (parsed?.v === 1) {
    value = parsed.value;
    ref = parsed.ref;
  }
  if (parsed?.v === 2) {
    ref = type === "span" ? parsed.spanRef : parsed.traceRef;
    if (parsed.key.kind !== "text") value = parsed.key.value;
    else {
      value = await resolveTextAnchor(tx, chain, query, type, window, {
        ...parsed,
        key: parsed.key,
      });
    }
  }
  return { value, ref };
}

/** The columns of a span that the trace and span lists read. */
const READ_COLUMNS = sql`n.trace_ref, n.span_ref, n.trace_id, n.span_id, n.parent_span_id, n.name, n.kind, n.service_name, n.scope_name, n.scope_version, n.started_at, n.ended_at, n.received_at, n.duration_ms, n.status`;
/**
 * The latest version of each span of `scope` as a derived table: `span` holds one row per received
 * span event, so the rows `scope` narrows to (chain key, window, ids) are reduced to the highest
 * `seq` of each span (`latestVersionOf`). Filters on attributes (service, status, text) go outside,
 * on the result, so they judge the latest version only.
 */
const latestOf = (scope: SQL): SQL =>
  sql`(${latestVersionOf(sql`select * from span where ${scope}`, READ_COLUMNS)}) t`;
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
async function resolveTextAnchor(
  tx: TenantTx,
  chain: LedgerContext,
  query: SpansQuery | TracesQuery,
  type: "span" | "trace",
  window: TraceWindow,
  parsed: z.infer<typeof v2Schema> & { key: Extract<Key, { kind: "text" }> },
) {
  const normalized = anchorValue(type, query.sort.startsWith("name_"));
  const where = sql`tenant_id=${chain.tenantId} and project_id=${chain.projectId} and environment_id=${chain.environmentId} and trace_ref=${parsed.traceRef} and received_at >= ${window.from}::timestamptz and received_at < ${window.to}::timestamptz`;
  const result = await tx.execute(
    type === "span"
      ? sql`select ${normalized} as value from ${latestOf(sql`${where} and span_ref=${parsed.spanRef}`)}`
      : sql`select ${normalized} as value from ${latestOf(where)} having count(*) > 0`,
  );
  const rows = z
    .array(z.object({ value: z.string().nullable() }))
    .parse(result);
  if (
    rows.length !== 1 ||
    (rows[0]!.value === null ? null : hash(rows[0]!.value)) !==
      parsed.key.fingerprint
  )
    throw bad();
  return rows[0]!.value;
}
type Prepared = Awaited<ReturnType<typeof prepareTraceQuery>>;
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
function ascending(sort: Sort) {
  return sort === "oldest" || sort.endsWith("_asc");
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
const FRACTION = /\.(\d{1,6})/;
/**
 * A timestamp as ISO 8601 UTC text with at least milliseconds and up to microseconds (`Date` keeps
 * only milliseconds, so the fraction is read from the driver's text).
 */
function isoMicros(v: Date | string): string {
  const iso = new Date(v).toISOString();
  if (v instanceof Date) return iso;
  let digits = (FRACTION.exec(v)?.[1] ?? "").padEnd(6, "0");
  while (digits.length > 3 && digits.endsWith("0"))
    digits = digits.slice(0, -1);
  return `${iso.slice(0, 19)}.${digits}Z`;
}
const dateString = z.union([z.date(), z.string()]).transform(isoMicros);
const spanRow = z.object({
  traceRef: z.string(),
  spanRef: z.string(),
  traceId: z.string(),
  spanId: z.string(),
  parentSpanId: z.string().nullable(),
  name: z.string(),
  kind: z.string(),
  serviceName: z.string().nullable(),
  scopeName: z.string().nullable(),
  scopeVersion: z.string().nullable(),
  startedAt: dateString.nullable(),
  endedAt: dateString.nullable(),
  receivedAt: dateString,
  durationMs: z.number().nullable(),
  status: z.string(),
});
const traceRow = z.object({
  traceRef: z.string(),
  traceId: z.string(),
  firstStartedAt: dateString.nullable(),
  lastEndedAt: dateString.nullable(),
  lastReceivedAt: dateString,
  durationMs: z.number().nullable(),
  spanCount: z.coerce.number(),
  errorCount: z.coerce.number(),
  rootCount: z.coerce.number(),
  serviceNames: z.array(z.string()),
  spanNames: z.array(z.string()),
  name: z.string(),
});
const spanColumns = sql`trace_ref as "traceRef", span_ref as "spanRef", trace_id as "traceId", span_id as "spanId", parent_span_id as "parentSpanId", name, kind, service_name as "serviceName", scope_name as "scopeName", scope_version as "scopeVersion", started_at as "startedAt", ended_at as "endedAt", received_at as "receivedAt", duration_ms as "durationMs", status`;
/**
 * `name` of a trace is the name of its root span (no parent), the earliest when there are several;
 * a trace whose root has not arrived (partial) takes its earliest span instead.
 */
const aggregate = sql`trace_ref as "traceRef", min(trace_id) as "traceId", min(started_at) as "firstStartedAt", max(ended_at) as "lastEndedAt", max(received_at) as "lastReceivedAt", case when max(ended_at)>=min(started_at) then (extract(epoch from (max(ended_at)-min(started_at)))*1000)::float8 end as "durationMs", count(*)::int as "spanCount", count(*) filter (where status='error')::int as "errorCount", count(*) filter (where parent_span_id is null)::int as "rootCount", coalesce((array_agg(distinct service_name collate "C" order by service_name collate "C") filter (where service_name is not null))[1:20], array[]::text[]) as "serviceNames", (array_agg(distinct name collate "C" order by name collate "C"))[1:20] as "spanNames", ${traceTitle} as "name"`;
function encode(
  chain: LedgerContext,
  type: "span" | "trace",
  p: Prepared,
  sort: Sort,
  key: Key,
  traceRef: string,
  spanRef?: string,
) {
  return Buffer.from(
    JSON.stringify({
      v: 2,
      environmentId: chain.environmentId,
      type,
      window: p.window,
      filterDigest: p.filterDigest,
      sort,
      key,
      traceRef,
      ...(spanRef ? { spanRef } : {}),
    }),
  ).toString("base64url");
}
function makeKey(sort: Sort, value: string | number | null): Key {
  switch (kind(sort)) {
    case "timestamp":
      return { kind: "timestamp", value: dateString.parse(value) };
    case "number":
      return {
        kind: "number",
        value: z.number().finite().nullable().parse(value),
      };
    case "status":
      return {
        kind: "status",
        value: z.enum(["error", "ok", "unset"]).parse(value),
      };
    case "text":
      return {
        kind: "text",
        fingerprint: value === null ? null : hash(z.string().parse(value)),
      };
  }
}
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
const sortValue = z.union([
  z.date().transform((v) => v.toISOString()),
  z.string(),
  z.number(),
  z.null(),
]);
function pageResult<T>(
  rows: T[],
  limit: number,
  window: TraceWindow,
  cursorFor: (last: T) => string,
) {
  const items = rows.slice(0, limit);
  const last = items.at(-1);
  return {
    items,
    window,
    nextCursor: rows.length > limit && last ? cursorFor(last) : null,
  };
}
/** List projected spans within the effective received-time window. */
export async function listSpans(
  tx: TenantTx,
  chain: LedgerContext,
  query: SpansQuery,
  p: Prepared,
) {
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
    encode(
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
  sql`with candidates as materialized (${candidates}) select ${aggregate} from candidates c cross join lateral (select distinct on (trace_id, span_id) ${traceColumns} from span where tenant_id=${chain.tenantId} and project_id=${chain.projectId} and environment_id=${chain.environmentId} and trace_ref = c."candidateRef" order by trace_id, span_id, seq desc) latest_spans where received_at >= ${p.window.from}::timestamptz and received_at < ${p.window.to}::timestamptz group by trace_ref`;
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
  const range = sql`tenant_id=${chain.tenantId} and project_id=${chain.projectId} and environment_id=${chain.environmentId} and received_at >= ${p.window.from}::timestamptz and received_at < ${p.window.to}::timestamptz and ${receivedBound(query.sort, p)}`;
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
  tx: TenantTx,
  chain: LedgerContext,
  query: TracesQuery,
  p: Prepared,
) {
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
    encode(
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
                and trace_id=${traceId} and pipeline_ref is not null and pipeline_name is not null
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
  tx: TenantTx,
  chain: LedgerContext,
  traceRef: string,
  spanRef?: string,
) {
  const where = sql`tenant_id=${chain.tenantId} and project_id=${chain.projectId} and environment_id=${chain.environmentId} and trace_ref=${traceRef}`;
  const [summary] = z
    .array(traceRow)
    .parse(
      await tx.execute(
        sql`select ${aggregate} from ${latestOf(where)} group by trace_ref`,
      ),
    );
  if (!summary)
    throw createError({ statusCode: 404, statusMessage: "Trace not found" });
  const wanted = spanRef
    ? z
        .array(spanRow)
        .parse(
          await tx.execute(
            sql`select ${spanColumns} from ${latestOf(sql`${where} and span_ref=${spanRef}`)}`,
          ),
        )
    : [];
  const room = MAX_DETAIL_SPANS - wanted.length;
  const notWanted = spanRef ? sql` and span_ref<>${spanRef}` : sql``;
  const rows = z
    .array(spanRow)
    .parse(
      await tx.execute(
        sql`select ${spanColumns} from ${latestOf(sql`${where}${notWanted}`)} order by span_id asc limit ${room + 1}`,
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
