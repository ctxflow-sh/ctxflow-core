/**
 * App calls (6-2 T13, D11): the HTTP, database and MCP calls of traces with no turn, which never
 * create one. Grouped by (service, protocol, host, route template) with counts and the median and
 * p95 duration over the raw rows of the window (R4, D22). An MCP client and server span that
 * paired are one call. Model and MCP transport (R2) are folded under the call they carry, as in
 * the turn view; one whose call is no row of these lists is a group of its own, marked as
 * transport, so nothing disappears (D1). Reads `call_operation` only; holds no content (AC12).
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
import type { OperationView } from "#shared/call-operations";
import { operationViews } from "./turn-operations";

type CallOperationRow = typeof callOperation.$inferSelect;

/** The host of a group: the MCP server by name (D19), else the address the span reported. */
const HOST = sql`(case when ${callOperation.protocol} = 'mcp' then coalesce(${callOperation.serverName}, ${callOperation.host}) else ${callOperation.host} end)`;

/** Which transport a row is: `model` (R2), `mcp` (the JSON-RPC of an MCP call) or null for a call. */
const TRANSPORT = sql`(case when ${callOperation.modelTransport} then 'model' when ${callOperation.mcpTransport} then 'mcp' end)`;

/** The row is a transport row with no operation row to fold under: it is listed as a group of its own. */
const ORPHAN_TRANSPORT = sql`not exists (
  select 1 from call_operation p
  where p.tenant_id = ${callOperation.tenantId} and p.project_id = ${callOperation.projectId}
    and p.environment_id = ${callOperation.environmentId} and p.trace_ref = ${callOperation.traceRef}
    and p.span_ref = ${callOperation.llmCallRef} and not p.model_transport and not p.mcp_transport)`;

/**
 * Calls of app traffic in a window: no turn, a paired MCP call once, and a transport row only when
 * no call of the lists carries it (else it is folded under that call).
 */
function appCallFilters(
  chain: LedgerContext,
  window: { from: string; to: string },
): SQL[] {
  return [
    ...inChain(callOperation, chain),
    isNull(callOperation.turnId),
    sql`(${TRANSPORT} is null or ${ORPHAN_TRANSPORT})`,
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
    transport: z.enum(["model", "mcp"]).nullable(),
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

/** The groups of app traffic in the window, most calls first: a page of at most `MAX_APP_CALL_GROUPS` from `offset`. */
export async function listAppCalls(
  tx: TenantTx,
  chain: LedgerContext,
  query: AppCallsQuery,
): Promise<AppCallsPage> {
  const window = windowOf(query);
  // Never negative (a clock that ran backwards must not skew the percentiles); null with no end.
  const duration = sql`(case when ${callOperation.endedAt} is null then null else greatest(0, extract(epoch from (${callOperation.endedAt} - ${callOperation.startedAt})) * 1000) end)`;
  const rows = groupRows.parse(
    await tx.execute(sql`
      select ${callOperation.serviceName} as service_name, ${callOperation.protocol} as protocol,
             ${HOST} as host, ${callOperation.targetTemplate} as target_template,
             ${TRANSPORT} as transport,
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
      group by 1, 2, 3, 4, 5
      order by calls desc, 1, 2, 3, 4, 5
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
      transport: r.transport,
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
 * Puts the transport rows (model and MCP JSON-RPC, R2) under the call whose span they name
 * (`llm_call_ref`), as the turn view does: into `view.transport`. A call's spans are all of its
 * pair. A transport row of no listed call is not here: it is a group of its own.
 */
async function foldTransport(
  tx: TenantTx,
  chain: LedgerContext,
  views: { view: OperationView; row: CallOperationRow; spans: string[] }[],
): Promise<void> {
  const traces = [...new Set(views.map(({ row }) => row.traceRef))];
  const refs = [...new Set(views.flatMap(({ spans }) => spans))];
  if (refs.length === 0) return;
  const carried = await tx
    .select()
    .from(callOperation)
    .where(
      and(
        ...inChain(callOperation, chain),
        isNull(callOperation.turnId),
        or(
          eq(callOperation.modelTransport, true),
          eq(callOperation.mcpTransport, true),
        ),
        inArray(callOperation.traceRef, traces),
        inArray(callOperation.llmCallRef, refs),
      ),
    );
  const parentOf = new Map(
    views.flatMap(({ view, row, spans }) =>
      spans.map((span) => [`${row.traceRef}|${span}`, view] as const),
    ),
  );
  for (const { view, row } of operationViews(carried)) {
    parentOf.get(`${row.traceRef}|${row.llmCallRef}`)?.transport.push(view);
  }
}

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
    keyIs(TRANSPORT, query.transport),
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
  const views = operationViews([...page, ...partners]);
  await foldTransport(tx, chain, views);
  const items = views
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
