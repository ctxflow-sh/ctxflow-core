/**
 * App calls: the HTTP, database and MCP calls of traces that run no turn and no step (a
 * step's own calls are in its run), which never create a turn. Grouped by (service, protocol, host,
 * route template) with counts and the median and p95 duration over the raw rows of the window. An
 * MCP client and server span that paired are one call. The JSON-RPC HTTP calls under an MCP call
 * are folded under it in the call list and are no call of their own. Reads `span` only (the
 * operation columns `app_*`); holds no content.
 *
 * "In no turn and no step" is read per trace: the trace has no agent, LLM, tool or step span. The
 * window is on the arrival of the span (`received_at`), like every window read of `span`.
 *
 * Accepted simplifications of the rewrite on `span`: the `transport` of a group is always null (the
 * groups of HTTP calls folded under a model or MCP call are no longer listed apart: they are the
 * transport of the call in the rows); a duplicated call is not merged.
 */
import { and, eq, inArray, sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import type {
  AppCallGroup,
  AppCallRow,
  AppCallRowsPage,
  AppCallRowsQuery,
  AppCallsPage,
  AppCallsQuery,
} from "#shared/data-views";
import { MAX_APP_CALL_GROUPS } from "#shared/data-views";
import { span } from "../db/schema";
import type { LedgerContext } from "../ledger";
import {
  decodeCursor,
  decodeJsonCursor,
  decodeTimeCursor,
  encodeTimeCursor,
  keysetAfter,
  validCursorTime,
} from "../utils/page";
import type { TenantTx } from "../utils/tenant";
import { activityPredicate, latestVersionOf } from "../trace/sql";
import { inChain, spanWindowFilters } from "./slice";
import { isTransportCarrierSql } from "./transport";
import {
  operationRowOf,
  operationViews,
  parseSpanTime,
  type OperationRow,
} from "./turn-operations";

/** The host of a group: the MCP server by name, else the address the span reported. */
const hostOf = (alias: string): SQL => {
  const a = sql.raw(alias);
  return sql`(case when ${a}.app_protocol = 'mcp' then coalesce(${a}.app_server, ${a}.app_host) else ${a}.app_host end)`;
};

/**
 * The span is app traffic: an operation that is not the server half of a pair, in a trace with no
 * agent, LLM, tool or step span, and (for an HTTP call) not under an MCP call span (its transport).
 * `alias` is the alias of the span row it tests; the chain is bound once. With `activityDone` the
 * caller has already left out the traces that have agent, LLM or tool spans (one window read of
 * index I1), so only the step and transport tests, which run per remaining row, are left.
 */
function appTraffic(
  chain: LedgerContext,
  alias: string,
  activityDone = false,
): SQL {
  const a = sql.raw(alias);
  const same = sql`x.tenant_id = ${chain.tenantId} and x.project_id = ${chain.projectId} and x.environment_id = ${chain.environmentId} and x.trace_id = ${a}.trace_id`;
  const activity = activityDone
    ? sql`x.step_name is not null and (x.step_kind is null or x.step_kind = 'generic')`
    : sql`x.turn_kind = 'agent' or x.llm_operation is not null or x.tool_name is not null or x.tool_kind is not null
           or (x.step_name is not null and (x.step_kind is null or x.step_kind = 'generic'))`;
  return sql`(${a}.app_protocol is not null
    and (${a}.pair_id is null or ${a}.app_side is distinct from 'server')
    and not exists (select 1 from span x where ${same} and (${activity}))
    and not (${a}.app_protocol = 'http' and exists (select 1 from span x where ${same}
      and x.span_id = ${a}.parent_span_id and ${isTransportCarrierSql("x")})))`;
}

/** Traces with an agent, LLM or tool span in the window: index I1 only, no heap. */
const busyTraces = (
  chain: LedgerContext,
  window: { from: string; to: string },
): SQL =>
  sql`select distinct trace_id from ${span} where ${and(...spanWindowFilters(chain, window))} and ${activityPredicate}`;

const windowOf = (q: { from: string; to: string }) => ({
  from: new Date(q.from).toISOString(),
  to: new Date(q.to).toISOString(),
});

const groupRows = z.array(
  z.object({
    service_name: z.string().nullable(),
    protocol: z.enum(["http", "db", "mcp"]),
    host: z.string().nullable(),
    target_template: z.string().nullable(),
    template_derived: z.boolean(),
    calls: z.number(),
    reads: z.number(),
    writes: z.number(),
    unknown: z.number(),
    errors: z.number(),
    median_ms: z.number().nullable(),
    p95_ms: z.number().nullable(),
    last_at: z.string(),
    group_count: z.number(),
  }),
);

/**
 * The groups of app traffic in the window, most calls first: a page of at most
 * `MAX_APP_CALL_GROUPS` from `offset`. Narrow first: the operation spans of the window, then their
 * latest version, then the per-trace test of app traffic, then the groups.
 */
export async function listAppCalls(
  tx: TenantTx,
  chain: LedgerContext,
  query: AppCallsQuery,
): Promise<AppCallsPage> {
  const window = windowOf(query);
  const narrow = and(
    ...spanWindowFilters(chain, window),
    sql`${span.appProtocol} in ('http', 'db', 'mcp')`,
  );
  const rows = groupRows.parse(
    await tx.execute(sql`
      with busy as materialized (${busyTraces(chain, window)}),
      a as (
        select distinct on (trace_id, span_id)
               trace_id, span_id, parent_span_id, service_name, app_protocol, app_host, app_server,
               app_target_template, app_template_derived, app_access, app_status, app_side,
               pair_id, started_at, ended_at
        from ${span}
        where ${narrow}
          and not exists (select 1 from busy b where b.trace_id = ${span.traceId})
        order by trace_id, span_id, seq desc),
      f as (select a.* from a where ${appTraffic(chain, "a", true)})
      select f.service_name as service_name, f.app_protocol as protocol, ${hostOf("f")} as host,
             f.app_target_template as target_template,
             coalesce(bool_or(f.app_template_derived), false) as template_derived,
             count(*)::int as calls,
             (count(*) filter (where f.app_access = 'read'))::int as reads,
             (count(*) filter (where f.app_access = 'write'))::int as writes,
             (count(*) filter (where f.app_access = 'unknown'))::int as unknown,
             (count(*) filter (where f.app_status = 'error'))::int as errors,
             -- never negative (a clock that ran backwards must not skew the percentiles); null with no end
             percentile_cont(0.5) within group (order by greatest(0, extract(epoch from (f.ended_at - f.started_at)) * 1000)) as median_ms,
             percentile_cont(0.95) within group (order by greatest(0, extract(epoch from (f.ended_at - f.started_at)) * 1000)) as p95_ms,
             max(f.started_at)::text as last_at,
             (count(*) over ())::int as group_count
      from f
      group by 1, 2, 3, 4
      order by calls desc, 1, 2, 3, 4
      limit ${MAX_APP_CALL_GROUPS} offset ${query.offset}`),
  );
  return {
    window,
    groupCount: rows[0]?.group_count ?? 0,
    nextOffset:
      query.offset + rows.length < (rows[0]?.group_count ?? 0)
        ? query.offset + rows.length
        : null,
    items: rows.map((r): AppCallGroup => ({
      serviceName: r.service_name,
      protocol: r.protocol,
      host: r.host,
      targetTemplate: r.target_template,
      transport: null,
      templateDerived: r.template_derived,
      calls: r.calls,
      reads: r.reads,
      writes: r.writes,
      unknown: r.unknown,
      errors: r.errors,
      medianMs: r.median_ms === null ? null : Math.round(r.median_ms),
      p95Ms: r.p95_ms === null ? null : Math.round(r.p95_ms),
      lastAt: parseSpanTime(r.last_at).toISOString(),
    })),
  };
}

/** Filter of one column on a group key: an absent key is a null column. */
const keyIs = (column: SQL, value: string | undefined): SQL =>
  value === undefined ? sql`${column} is null` : sql`${column} = ${value}`;

/** The `id` of the latest version of each span among the rows `narrowed` selects (`latestVersionOf`). */
const latestIds = (narrowed: SQL): SQL => {
  const latest = latestVersionOf(narrowed, sql`n.id`);
  return sql`select n.id from (${latest}) n`;
};

/**
 * The keyset position of a calls page: the arrival as Postgres prints it (microseconds) and the span id.
 * A cursor of the old format (`ISO time|id`, milliseconds) is still read, so a page that was open at a
 * deploy goes on.
 */
function decodeRowsCursor(cursor: string): { time: string; id: number } {
  const [first] = decodeJsonCursor(cursor);
  if (first === undefined) {
    const old = decodeCursor(cursor, true);
    const time = old.time?.toISOString().replace("T", " ").replace("Z", "+00");
    if (time === undefined || !validCursorTime(time)) {
      throw createError({ statusCode: 400, statusMessage: "Invalid cursor" });
    }
    return { time, id: old.id };
  }
  const { time, key } = decodeTimeCursor(cursor);
  if (typeof key !== "number" || !Number.isSafeInteger(key) || key <= 0) {
    throw createError({ statusCode: 400, statusMessage: "Invalid cursor" });
  }
  return { time, id: key };
}

/**
 * The calls of one group, newest first (keyset on arrival, id). A paired MCP call is one row: its
 * server span is merged into the client one (`operationViews`), and the HTTP calls inside it are
 * folded under it as its transport. A group of transport (`transport` in the query) no longer
 * exists: it has no calls.
 */
export async function listAppCallRows(
  tx: TenantTx,
  chain: LedgerContext,
  query: AppCallRowsQuery,
): Promise<AppCallRowsPage> {
  const window = windowOf(query);
  if (query.transport !== undefined) {
    return { window, items: [], nextCursor: null };
  }
  const after =
    query.cursor === undefined ? null : decodeRowsCursor(query.cursor);
  // Narrow first: the rows of the group in the window, in traces with no agent, LLM or tool span;
  // then their latest version; then the per-row tests of app traffic; then the page.
  const narrowed = and(
    ...spanWindowFilters(chain, window),
    eq(span.appProtocol, query.protocol),
    keyIs(sql`${span.serviceName}`, query.serviceName),
    keyIs(hostOf("span"), query.host),
    keyIs(sql`${span.appTargetTemplate}`, query.targetTemplate),
    sql`not exists (select 1 from busy b where b.trace_id = ${span.traceId})`,
  );
  const keyset =
    after === null
      ? sql`true`
      : keysetAfter(
          [sql`g.received_at`, sql`g.id`],
          [sql`${after.time}::timestamptz`, sql`${after.id}`],
          "desc",
        );
  const ids = z
    .array(z.object({ id: z.coerce.number(), received_at: z.string() }))
    .parse(
      await tx.execute(sql`
        with busy as materialized (${busyTraces(chain, window)}),
        g as (${latestVersionOf(
          sql`select * from span where ${narrowed}`,
          sql`n.id, n.received_at, n.trace_id, n.span_id, n.parent_span_id, n.app_protocol, n.pair_id, n.app_side, n.started_at, n.ended_at`,
        )})
        select g.id, g.received_at::text as received_at from g
        where ${keyset} and ${appTraffic(chain, "g", true)}
        order by g.received_at desc, g.id desc
        limit ${query.limit + 1}`),
    );
  // The page order is the query's (arrival in microseconds, then id): a Date only holds milliseconds.
  const rank = new Map(ids.map((r, i) => [r.id, i]));
  const found = (
    ids.length === 0
      ? []
      : await tx
          .select()
          .from(span)
          .where(
            inArray(
              span.id,
              ids.map((r) => r.id),
            ),
          )
  ).sort((x, y) => (rank.get(x.id) ?? 0) - (rank.get(y.id) ?? 0));
  const page = found.slice(0, query.limit);
  const last = page.at(-1);
  const lastAt = ids.find((r) => r.id === last?.id)?.received_at;
  const traces = [...new Set(page.map((r) => r.traceId))];
  const pairIds = [
    ...new Set(page.flatMap((r) => (r.pairId === null ? [] : [r.pairId]))),
  ];
  const pairIdSql =
    pairIds.length === 0 ? [sql`null`] : pairIds.map((p) => sql`${p}`);
  // The server halves of the paired calls, and the HTTP calls of the MCP calls of the page.
  const related =
    traces.length === 0
      ? []
      : await tx
          .select()
          .from(span)
          .where(
            and(
              ...inChain(span, chain),
              sql`${span.id} in (${latestIds(
                sql`select * from span where ${and(
                  ...inChain(span, chain),
                  inArray(span.traceId, traces),
                  sql`(${span.appProtocol} = 'http' or (${span.appSide} = 'server' and ${span.pairId} in (${sql.join(
                    pairIdSql,
                    sql`, `,
                  )})))`,
                )}`,
              )})`,
            ),
          );
  const pageIds = new Set(page.map((r) => r.id));
  const toRow = (s: (typeof page)[number]): OperationRow | null =>
    operationRowOf(chain.environmentId, s);
  const pageRows = page.flatMap((s) => toRow(s) ?? []);
  const partners = related.flatMap((s) =>
    s.appSide === "server" && s.pairId !== null && !pageIds.has(s.id)
      ? (toRow(s) ?? [])
      : [],
  );
  const views = operationViews([...pageRows, ...partners]);
  // The transport of an MCP call: the HTTP calls of its trace that run inside it in time.
  const transport = operationViews(
    related.flatMap((s) =>
      s.appProtocol === "http" && !pageIds.has(s.id) ? (toRow(s) ?? []) : [],
    ),
  );
  for (const t of transport) {
    const host = views
      .filter(
        ({ row }) =>
          row.protocol === "mcp" &&
          row.traceRef === t.row.traceRef &&
          row.startedAt <= t.row.startedAt &&
          (row.endedAt === null ||
            (t.row.endedAt !== null && row.endedAt >= t.row.endedAt)),
      )
      .sort((a, b) => b.row.startedAt.getTime() - a.row.startedAt.getTime())[0];
    host?.view.transport.push(t.view);
  }
  const order = new Map(page.map((r, i) => [r.id, i]));
  const items = views
    .filter(({ row }) => pageIds.has(row.id))
    .sort((a, b) => (order.get(a.row.id) ?? 0) - (order.get(b.row.id) ?? 0))
    .map(({ view, row }): AppCallRow => ({
      ...view,
      serviceName: row.serviceName,
      traceId: row.traceRef,
    }));
  return {
    window,
    items,
    nextCursor:
      found.length > query.limit && last && lastAt !== undefined
        ? encodeTimeCursor(lastAt, last.id)
        : null,
  };
}
