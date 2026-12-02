/**
 * App calls (6-2 T13, D11): the HTTP, database and MCP calls of traces with no turn, which never
 * create one. Grouped by (service, protocol, host, route template) with counts and the median and
 * p95 duration over the raw rows of the window (R4, D22). An MCP client and server span that
 * paired are one call; the model and MCP transport are left out (R2). Reads `call_operation` only; holds
 * no content (AC12).
 */
import {
  and,
  desc,
  eq,
  inArray,
  isNull,
  lt,
  or,
  sql,
  type SQL,
} from "drizzle-orm";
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
import { callOperation } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { decodeCursor, encodeCursor } from "../utils/page";
import type { TenantTx } from "../utils/tenant";
import { inChain } from "./slice";
import { operationViews } from "./turn-operations";

/** The host of a group: the MCP server by name (D19), else the address the span reported. */
const HOST = sql`(case when ${callOperation.protocol} = 'mcp' then coalesce(${callOperation.serverName}, ${callOperation.host}) else ${callOperation.host} end)`;

/** Calls of app traffic in a window: no turn, not model transport, and a paired MCP call once. */
function appCallFilters(
  chain: LedgerContext,
  window: { from: string; to: string },
): SQL[] {
  return [
    ...inChain(callOperation, chain),
    isNull(callOperation.turnId),
    eq(callOperation.modelTransport, false),
    eq(callOperation.mcpTransport, false),
    or(isNull(callOperation.pairId), eq(callOperation.side, "client")) as SQL,
    sql`${callOperation.startedAt} >= ${window.from}::timestamptz`,
    sql`${callOperation.startedAt} < ${window.to}::timestamptz`,
  ];
}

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

/** The groups of app traffic in the window, most calls first (at most `MAX_APP_CALL_GROUPS`). */
export async function listAppCalls(
  tx: TenantTx,
  chain: LedgerContext,
  query: AppCallsQuery,
): Promise<AppCallsPage> {
  const window = windowOf(query);
  const duration = sql`(extract(epoch from (${callOperation.endedAt} - ${callOperation.startedAt})) * 1000)`;
  const rows = groupRows.parse(
    await tx.execute(sql`
      select ${callOperation.serviceName} as service_name, ${callOperation.protocol} as protocol,
             ${HOST} as host, ${callOperation.targetTemplate} as target_template,
             bool_or(${callOperation.templateDerived}) as template_derived,
             count(*)::int as calls,
             (count(*) filter (where ${callOperation.access} = 'read'))::int as reads,
             (count(*) filter (where ${callOperation.access} = 'write'))::int as writes,
             (count(*) filter (where ${callOperation.access} = 'unknown'))::int as unknown,
             (count(*) filter (where ${callOperation.status} = 'error'))::int as errors,
             percentile_cont(0.5) within group (order by ${duration}) as median_ms,
             percentile_cont(0.95) within group (order by ${duration}) as p95_ms,
             max(${callOperation.startedAt})::text as last_at,
             (count(*) over ())::int as group_count
      from ${callOperation}
      where ${and(...appCallFilters(chain, window))}
      group by 1, 2, 3, 4
      order by calls desc, 1, 2, 3, 4
      limit ${MAX_APP_CALL_GROUPS}`),
  );
  return {
    window,
    groupCount: rows[0]?.group_count ?? 0,
    items: rows.map((r): AppCallGroup => ({
      serviceName: r.service_name,
      protocol: r.protocol,
      host: r.host,
      targetTemplate: r.target_template,
      templateDerived: r.template_derived,
      calls: r.calls,
      reads: r.reads,
      writes: r.writes,
      unknown: r.unknown,
      errors: r.errors,
      medianMs: r.median_ms === null ? null : Math.round(r.median_ms),
      p95Ms: r.p95_ms === null ? null : Math.round(r.p95_ms),
      lastAt: new Date(r.last_at).toISOString(),
    })),
  };
}

/** Filter of one column on a group key: an absent key is a null column. */
const keyIs = (column: SQL, value: string | undefined): SQL =>
  value === undefined ? sql`${column} is null` : sql`${column} = ${value}`;

/**
 * The calls of one group, newest first (keyset on start time, id). A paired MCP call is one row:
 * its server span is merged into the client one (`operationViews`).
 */
export async function listAppCallRows(
  tx: TenantTx,
  chain: LedgerContext,
  query: AppCallRowsQuery,
): Promise<AppCallRowsPage> {
  const window = windowOf(query);
  const after =
    query.cursor === undefined ? null : decodeCursor(query.cursor, true);
  const filters = [
    ...appCallFilters(chain, window),
    eq(callOperation.protocol, query.protocol),
    keyIs(sql`${callOperation.serviceName}`, query.serviceName),
    keyIs(HOST, query.host),
    keyIs(sql`${callOperation.targetTemplate}`, query.targetTemplate),
    ...(after === null || after.time === null
      ? []
      : [
          or(
            lt(callOperation.startedAt, after.time),
            and(
              eq(callOperation.startedAt, after.time),
              lt(callOperation.id, after.id),
            ),
          ) as SQL,
        ]),
  ];
  const found = await tx
    .select()
    .from(callOperation)
    .where(and(...filters))
    .orderBy(desc(callOperation.startedAt), desc(callOperation.id))
    .limit(query.limit + 1);
  const page = found.slice(0, query.limit);
  const pairIds = [
    ...new Set(page.flatMap((r) => (r.pairId === null ? [] : [r.pairId]))),
  ];
  const partners =
    pairIds.length === 0
      ? []
      : await tx
          .select()
          .from(callOperation)
          .where(
            and(
              ...inChain(callOperation, chain),
              inArray(callOperation.pairId, pairIds),
              inArray(callOperation.traceRef, [
                ...new Set(page.map((r) => r.traceRef)),
              ]),
              eq(callOperation.side, "server"),
              isNull(callOperation.turnId),
            ),
          );
  const last = page.at(-1);
  const serviceOf = new Map(page.map((r) => [r.id, r]));
  const items = operationViews([...page, ...partners])
    .filter(({ row }) => serviceOf.has(row.id))
    .sort(
      (a, b) =>
        b.row.startedAt.getTime() - a.row.startedAt.getTime() ||
        b.row.id - a.row.id,
    )
    .map(({ view, row }): AppCallRow => ({
      ...view,
      serviceName: row.serviceName,
      traceId: row.traceRef,
    }));
  return {
    window,
    items,
    nextCursor:
      found.length > query.limit && last
        ? encodeCursor(last.startedAt, last.id)
        : null,
  };
}
