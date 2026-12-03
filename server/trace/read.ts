import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import type {
  SpansQuery,
  TracesQuery,
  TraceWindow,
  SpanSummary,
} from "#shared/trace-read";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";

const bad = () =>
  createError({ statusCode: 400, statusMessage: "Invalid trace query" });
const cursorSchema = z.object({
  v: z.literal(1),
  environmentId: z.string(),
  type: z.enum(["span", "trace"]),
  window: z.object({
    from: z.string().datetime({ offset: true }),
    to: z.string().datetime({ offset: true }),
  }),
  filters: z.string(),
  sort: z.enum(["newest", "oldest", "duration_desc"]),
  value: z.union([z.string(), z.number(), z.null()]),
  ref: z.string().regex(/^[A-Za-z0-9_-]{22}$/),
});
type Cursor = z.infer<typeof cursorSchema>;
/** Validate cursor binding and freeze the effective window before maintenance. */
export function prepareTraceQuery(
  environmentId: string,
  query: SpansQuery | TracesQuery,
  type: "span" | "trace",
) {
  const { cursor, from, to, limit, ...filters } = query;
  const binding = JSON.stringify(filters);
  let parsed: Cursor | undefined;
  if (cursor) {
    try {
      if (!/^[A-Za-z0-9_-]+$/.test(cursor)) throw bad();
      parsed = cursorSchema.parse(
        JSON.parse(Buffer.from(cursor, "base64url").toString("utf8")),
      );
    } catch {
      throw bad();
    }
    if (
      parsed.environmentId !== environmentId ||
      parsed.type !== type ||
      parsed.filters !== binding ||
      parsed.sort !== query.sort ||
      (query.sort === "duration_desc"
        ? parsed.value !== null && typeof parsed.value !== "number"
        : typeof parsed.value !== "string" ||
          !Number.isFinite(Date.parse(parsed.value)))
    )
      throw bad();
  }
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
  return { window, parsed, binding, limit };
}
function filters(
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
function order(sort: SpansQuery["sort"], value: SQL, ref: SQL) {
  return sort === "oldest"
    ? sql`${value} asc, ${ref} asc`
    : sql`${value} desc nulls last, ${ref} asc`;
}
function after(
  sort: SpansQuery["sort"],
  value: SQL,
  ref: SQL,
  cursor: Cursor | undefined,
) {
  if (!cursor) return sql`true`;
  if (sort === "duration_desc")
    return cursor.value === null
      ? sql`${value} is null and ${ref}>${cursor.ref}`
      : sql`(${value}<${cursor.value} or ${value} is null or (${value}=${cursor.value} and ${ref}>${cursor.ref}))`;
  return sort === "oldest"
    ? sql`(${value}>${cursor.value}::timestamptz or (${value}=${cursor.value}::timestamptz and ${ref}>${cursor.ref}))`
    : sql`(${value}<${cursor.value}::timestamptz or (${value}=${cursor.value}::timestamptz and ${ref}>${cursor.ref}))`;
}
const dateString = z
  .union([z.date(), z.string()])
  .transform((v) => new Date(v).toISOString());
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
});
const spanColumns = sql`trace_ref as "traceRef", span_ref as "spanRef", trace_id as "traceId", span_id as "spanId", parent_span_id as "parentSpanId", name, kind, service_name as "serviceName", scope_name as "scopeName", scope_version as "scopeVersion", started_at as "startedAt", ended_at as "endedAt", received_at as "receivedAt", duration_ms as "durationMs", status`;
const aggregate = sql`trace_ref as "traceRef", min(trace_id) as "traceId", min(started_at) as "firstStartedAt", max(ended_at) as "lastEndedAt", max(received_at) as "lastReceivedAt", case when max(ended_at)>=min(started_at) then (extract(epoch from (max(ended_at)-min(started_at)))*1000)::float8 end as "durationMs", count(*)::int as "spanCount", count(*) filter (where status='error')::int as "errorCount", count(*) filter (where parent_span_id is null)::int as "rootCount", coalesce((array_agg(distinct service_name order by service_name) filter (where service_name is not null))[1:20], array[]::text[]) as "serviceNames", (array_agg(distinct name order by name))[1:20] as "spanNames"`;
function encode(
  chain: LedgerContext,
  type: "span" | "trace",
  window: TraceWindow,
  binding: string,
  sort: SpansQuery["sort"],
  value: string | number | null,
  ref: string,
) {
  return Buffer.from(
    JSON.stringify({
      v: 1,
      environmentId: chain.environmentId,
      type,
      window,
      filters: binding,
      sort,
      value,
      ref,
    }),
  ).toString("base64url");
}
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
  p: ReturnType<typeof prepareTraceQuery>,
) {
  const value =
      query.sort === "duration_desc" ? sql`duration_ms` : sql`received_at`,
    ref = sql`span_ref`;
  const result = await tx.execute(
    sql`select ${spanColumns} from span_projection where ${filters(chain, query, p.window)} and ${after(query.sort, value, ref, p.parsed)} order by ${order(query.sort, value, ref)} limit ${p.limit + 1}`,
  );
  const rows = z
    .array(spanRow)
    .parse(result)
    .slice(0, p.limit + 1);
  return pageResult(rows, p.limit, p.window, (last) =>
    encode(
      chain,
      "span",
      p.window,
      p.binding,
      query.sort,
      query.sort === "duration_desc" ? last.durationMs : last.receivedAt,
      last.spanRef,
    ),
  );
}
/** List trace summaries after filtering matching spans. */
export async function listTraces(
  tx: TenantTx,
  chain: LedgerContext,
  query: TracesQuery,
  p: ReturnType<typeof prepareTraceQuery>,
) {
  const value =
      query.sort === "duration_desc"
        ? sql`"durationMs"`
        : sql`"lastReceivedAt"`,
    ref = sql`"traceRef"`;
  const windowFilter = filters(
    chain,
    { limit: query.limit, sort: query.sort },
    p.window,
  );
  const result = await tx.execute(
    sql`with candidates as (select distinct trace_ref from span_projection where ${filters(chain, query, p.window)}), grouped as (select ${aggregate} from span_projection where ${windowFilter} and trace_ref in (select trace_ref from candidates) group by trace_ref) select * from grouped where ${after(query.sort, value, ref, p.parsed)} order by ${order(query.sort, value, ref)} limit ${p.limit + 1}`,
  );
  const rows = z.array(traceRow).parse(result);
  return pageResult(rows, p.limit, p.window, (last) =>
    encode(
      chain,
      "trace",
      p.window,
      p.binding,
      query.sort,
      query.sort === "duration_desc" ? last.durationMs : last.lastReceivedAt,
      last.traceRef,
    ),
  );
}
/** Return bounded observed spans and summary for one trace. */
export async function detail(
  tx: TenantTx,
  chain: LedgerContext,
  traceRef: string,
) {
  const where = sql`tenant_id=${chain.tenantId} and project_id=${chain.projectId} and environment_id=${chain.environmentId} and trace_ref=${traceRef}`;
  const [summary] = z
    .array(traceRow)
    .parse(
      await tx.execute(
        sql`select ${aggregate} from span_projection where ${where} group by trace_ref`,
      ),
    );
  if (!summary)
    throw createError({ statusCode: 404, statusMessage: "Trace not found" });
  const rows = z
    .array(spanRow)
    .parse(
      await tx.execute(
        sql`select ${spanColumns} from span_projection where ${where} order by span_id asc limit 1001`,
      ),
    );
  const spans: SpanSummary[] = rows.slice(0, 1000);
  const parents = [
    ...new Set(spans.flatMap((s) => (s.parentSpanId ? [s.parentSpanId] : []))),
  ];
  const found = parents.length
    ? z.array(z.object({ spanId: z.string() })).parse(
        await tx.execute(
          sql`select span_id as "spanId" from span_projection where ${where} and span_id in (${sql.join(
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
    truncated: rows.length > 1000,
    missingParentCount: spans.filter(
      (s) => s.parentSpanId && !ids.has(s.parentSpanId),
    ).length,
    observation: "observed" as const,
  };
}
