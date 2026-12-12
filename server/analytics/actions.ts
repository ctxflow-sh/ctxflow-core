/**
 * Actions per end user: tool calls grouped by the user they ran for. The unit is the logical call:
 * the client and the server row of one call count once (same rule as the turn page).
 *
 * Every read goes to `span` only. A tool call is a span with `tool_kind`; the two sides of one call
 * are rebuilt here, at read, on the rows already narrowed to the window:
 * - the rows with the same `pair_id` of a trace are one call;
 * - a server row with no `pair_id` joins the client row of the same trace and tool name that
 *   contains it in time (the innermost one);
 * - a row that pairs with nothing is a call of its own.
 * The end user of a call is its own `end_user_ref`, else the single user of its trace, else the
 * innermost user mark that contains it in time (rules 0 to 2 of `labelTrace`). What a tool did
 * (read, write) and where (targets) come from the operation spans that run inside the call in time.
 * Calls whose user is unknown are the "unattributed" bucket. Pure function of the database: the
 * caller opens the tenant transaction.
 *
 * The agent of a call is the innermost agent turn span (`agentTurnSpan`, the one-hop sub-agent rule) of its trace that
 * contains it in time; the agent filter of every read here uses it, before any limit.
 *
 * Accepted simplifications of the rewrite on `span` (each one is a known loss, not a bug):
 * - the merge of duplicated calls and of same-name tool rows of the former per-tool reads is not rebuilt: a
 *   duplicated tool call can count twice;
 * - the call has no `turnSeq` (the turn is named by `turnRef`);
 * - the user of a call is read from the marks of the same window (aggregates) or trace (a page).
 */
import { z } from "zod";
import { and, desc, sql, type SQL } from "drizzle-orm";
import { ACCESS_VALUES, type OperationAccess } from "#shared/operation-access";
import type {
  ActionCall,
  ActionSide,
  ActionCallPage,
  ActionCallsQuery,
  ActionTotals,
  ActionUsersPage,
  ActionUsersQuery,
  ToolStatsPage,
  ToolStatsQuery,
  ToolTarget,
  ToolTargetsPage,
  ToolTargetsQuery,
} from "#shared/actions";
import { MAX_TARGETS_PER_TOOL, MAX_TOOLS } from "#shared/actions";
import { UNNAMED_TOOL } from "#shared/agent-read";
import { span } from "../db/schema";
import type { LedgerContext } from "../ledger";
import {
  decodeCountCursor,
  decodeTimeCursor,
  encodeCountCursor,
  encodeTimeCursor,
  keysetAfter,
} from "../utils/page";
import type { TenantTx } from "../utils/tenant";
import {
  callTwinsSql,
  isToolRowSql,
  transportOfSql,
  twinMatchSql,
  type PairColumns,
} from "./call-pairing";
import { carrierSql } from "./transport";
import { conversationRefOf, turnRefOf } from "./refs";
import { presentSignals, unavailableReason } from "./metrics";
import {
  agentIdSql,
  agentTurnSpan,
  spanSliceFilters,
  spanWindowFilters,
  traceIdsWhere,
  type SpanSlice,
} from "./slice";
import { activityPredicate, latestSpan, latestVersionOf } from "../trace/sql";
import { labelTraces, MAX_TRACES_PER_LOAD } from "./trace-labels";

/** Calls need S3 (tools); a breakdown by user also needs S2 (identity), as M4 does. */
const NEEDS_CALLS = { requires: ["S3"] } as const;
const NEEDS_CALLS_BY_USER = { requires: ["S2", "S3"] } as const;

/** Tools listed in the summary of the actions. */
const TOP_TOOLS = 10;

/** S2 can be unlocked by a conversation id alone, so the note says it. */
const S2_NOTE =
  " (Identity can come from session.id / gen_ai.conversation.id alone; the per-user breakdown also needs user.id)";

/** Reason the actions are unavailable in the environment, null when they can be computed. */
async function unavailableActions(
  tx: TenantTx,
  chain: LedgerContext,
  byUser: boolean,
): Promise<string | null> {
  const present = await presentSignals(tx, chain);
  const reason = unavailableReason(
    byUser ? NEEDS_CALLS_BY_USER : NEEDS_CALLS,
    present,
    false,
  );
  return reason !== null && byUser && !present.has("S2")
    ? `${reason}${S2_NOTE}`
    : reason;
}

// ---------------------------------------------------------------------------------------------
// The logical calls of a narrowed set of spans
// ---------------------------------------------------------------------------------------------

/** The kinds of transport carrier, over unqualified columns (`transport.ts`). */
const CARRIER = carrierSql();

/** `chain` as a SQL predicate on unqualified `span` columns. */
const chainSql = (chain: LedgerContext): SQL =>
  sql`tenant_id = ${chain.tenantId} and project_id = ${chain.projectId} and environment_id = ${chain.environmentId}`;

/**
 * The span is a tool call: kind `tool`, or kind `retrieval` with a name of its own (a native or MCP
 * tool that returns items). The generic `retrieval` span of a framework and `rerank` are not tool
 * calls. Unqualified columns.
 */
const IS_TOOL_SQL = isToolRowSql(sql`tool_kind`, sql`tool_name`);

/** {@link IS_TOOL_SQL} on the qualified columns of the outer `span`. */
const IS_TOOL_ROW_SQL = isToolRowSql(
  sql`${span.toolKind}`,
  sql`${span.toolName}`,
);

/** The columns of a tool row that the pairing rule (`call-pairing.ts`) reads. */
const TWIN_COLUMNS: PairColumns = {
  parentSpanId: "parent_span_id",
  name: "tool_name",
  side: "tool_side",
  pairId: "pair_id",
  startedAt: "started_at",
  endedAt: "ended_at",
};

/** Which parts of the logical calls a read needs: each costs a read of the operation or user spans. */
interface CallParts {
  /** What each call did (`access`) and the operations that ran inside it (`op_call`). */
  operations: boolean;
  /** The end user of each call (`user_ref`). */
  user: boolean;
  /** Only the columns the tool reads use (`tool_name`, `failed`, `duration_ms`, `access`, the call key). */
  slim?: boolean;
  /** Only the columns a count per user and tool uses (`tool_name`, `failed`, `remote`, `started_at_text`, `user_ref`). */
  counts?: boolean;
  /** A SELECT of trace ids: `callsCtes` reads only these traces (`narrow` and `siblingsNarrow`), the SELECT runs once as the CTE `cand_traces`. */
  candidates?: SQL;
  /** Keep only the calls whose agent (innermost containing agent turn) is this one. */
  agent?: string;
}

/**
 * The columns of `tool_rows`. Every column a CTE carries is sorted and grouped over every tool row of
 * the window: a read takes only the ones it uses.
 */
function toolRowColumns(parts: CallParts, full: boolean): SQL {
  return sql.join(
    [
      sql`trace_id, span_id, parent_span_id, received_at, started_at, ended_at, tool_name`,
      sql`coalesce(tool_side, 'client') as tool_side, tool_status, pair_id`,
      sql`${IS_TOOL_SQL} as is_tool`,
      ...(full ? [sql`span_ref, trace_ref`] : []),
      parts.operations
        ? sql`tool_remote, tool_server, tool_declared_op`
        : sql`tool_remote`,
      ...(parts.user ? [sql`end_user_ref`] : []),
    ],
    sql`, `,
  );
}

/** The aggregates of `calls_base` (one row per logical call), as the read needs them. */
function callBaseColumns(parts: CallParts, full: boolean): SQL {
  return sql.join(
    [
      ...(full
        ? [
            sql`(array_agg(k.span_ref order by k.started_at nulls last, k.span_id))[1] as span_ref, array_agg(k.span_id) as span_ids, min(k.trace_ref) as trace_ref`,
          ]
        : []),
      sql`coalesce(min(k.started_at), min(k.received_at)) as started_at, max(k.ended_at) as ended_at`,
      sql`coalesce((array_agg(k.tool_name order by (k.tool_name = ${UNNAMED_TOOL}), (not k.is_tool), (k.tool_side = 'server') desc, k.span_id))[1], ${UNNAMED_TOOL}) as tool_name`,
      ...(full
        ? [
            sql`string_agg(distinct k.tool_side, ',' order by k.tool_side) as sides`,
          ]
        : []),
      sql`(coalesce(bool_or(k.tool_remote), false) or bool_or(k.tool_side = 'server')) as remote`,
      sql`coalesce(bool_or(k.tool_status = 'error'), false) as failed`,
      ...(full
        ? [
            sql`(case when bool_or(k.tool_status = 'error') then 'error' when bool_or(k.tool_status = 'ok') then 'ok' else max(k.tool_status) end) as status`,
          ]
        : []),
      ...(parts.user
        ? [
            sql`(array_agg(k.end_user_ref order by (k.tool_side = 'server'), k.span_id collate "C") filter (where k.end_user_ref is not null))[1] as own_user`,
          ]
        : []),
      ...(parts.operations
        ? [
            sql`(array_agg(k.tool_declared_op) filter (where k.tool_declared_op is not null))[1] as declared_op`,
          ]
        : []),
      // never negative (a clock that ran backwards must not skew the percentiles); null with no end
      sql`(greatest(0, extract(epoch from (max(k.ended_at) - min(k.started_at))) * 1000))::float8 as duration_ms`,
    ],
    sql`, `,
  );
}

/** The columns of the last CTE `calls`: the tool reads, the counts per user, or every column. */
function callColumns(parts: CallParts, access: SQL, user: SQL): SQL {
  if (parts.slim)
    return sql`b.trace_id, b.call_key, b.tool_name, b.failed, b.duration_ms, ${access} as access`;
  if (parts.counts)
    return sql`b.trace_id, b.call_key, b.tool_name, b.remote, b.failed, b.started_at::text as started_at_text, ${user} as user_ref`;
  return sql`b.trace_id, b.call_key, b.span_ref, b.span_ids, b.trace_ref, b.started_at,
             b.started_at::text as started_at_text, b.tool_name, b.sides, b.remote, b.failed,
             b.status, b.duration_ms, ${access} as access, ${user} as user_ref`;
}

/**
 * The CTEs that build the logical calls of the spans `narrow` selects (a SQL predicate on `span`:
 * the chain, a window or a set of traces). Narrow first: only the latest version of the tool rows
 * `narrow` selects are read; the operation spans and the user marks come from `siblingsNarrow` (the same window, or
 * the traces of a page), the user marks are read only when some call names no user, with one scan of the same range (no probe per trace). The last CTE is `calls`: one row per logical call.
 */
function callsCtes(
  chain: LedgerContext,
  narrow: SQL,
  parts: CallParts,
  siblingsNarrow: SQL,
): SQL {
  const full = parts.slim !== true && parts.counts !== true;
  if (parts.candidates !== undefined) {
    const only = sql` and trace_id in (select trace_id from cand_traces)`;
    narrow = sql`${narrow}${only}`;
    siblingsNarrow = sql`${siblingsNarrow}${only}`;
  }
  const rowColumns = toolRowColumns(parts, full);
  const ctes: SQL[] =
    parts.candidates === undefined
      ? []
      : [sql`cand_traces as materialized (${parts.candidates})`];
  ctes.push(
    sql`tool_rows as (
      select distinct on (trace_id, span_id) ${rowColumns}
      from ${span}
      where ${narrow} and tool_kind is not null
      order by trace_id, span_id, seq desc)`,
    // A server row with no pair id joins the innermost client row of the same name that contains it.
    callTwinsSql("twin", "tool_rows", TWIN_COLUMNS),
    sql`keyed as (
      select r.*, (case when r.pair_id is not null then 'pair:' || r.pair_id
                        else 'span:' || coalesce(t.client_span_id, r.span_id) end) as call_key
      from tool_rows r
      left join twin t on t.trace_id = r.trace_id and t.span_id = r.span_id)`,
    sql`calls_base as (
      select k.trace_id, k.call_key, ${callBaseColumns(parts, full)}
      from keyed k
      group by k.trace_id, k.call_key
      having bool_or(k.is_tool))`,
  );
  if (parts.operations) {
    ctes.push(
      // The operation spans in `siblingsNarrow` (the window of the read, or the traces of a page). They are
      // joined to the calls by trace id; a span outside the window is not seen, the same edge as the tool rows
      // have. An HTTP span whose parent is a carrier is transport, never an operation of the tool
      // (`transport.ts`), as an anti join against the carriers of the window.
      sql`ops as (
        select distinct on (trace_id, span_id)
               trace_id, span_id, parent_span_id, started_at, ended_at, app_protocol, app_operation, app_host,
               app_server, app_system, app_target, app_target_template, app_template_derived,
               app_access, app_side, pair_id, app_protocol_call, tool_side, obs_kind
        from ${span}
        where ${siblingsNarrow}
          and (app_protocol is not null or obs_kind = 'record_write')
        order by trace_id, span_id, seq desc)`,
      // The carriers an HTTP row can be the transport of (a membership test: a duplicate changes nothing, so no
      // distinct), narrowed to the window: model calls (the activity
      // index), the MCP client rows of the tool rows and the MCP client requests among the operations.
      sql`transport_carriers as materialized (
        select trace_id, span_id from ${span}
        where ${siblingsNarrow} and ${CARRIER.model}
        union all
        select trace_id, span_id from tool_rows
        where ${CARRIER.mcpTool}
        union all
        select trace_id, span_id from ops where ${CARRIER.mcpRequest})`,
      sql`op_child as (
        select o.trace_id, o.span_id, o.started_at, o.ended_at, o.app_protocol,
               o.app_operation, o.app_host, o.app_server, o.app_system, o.app_template_derived,
               coalesce(o.app_target_template, o.app_target) as target,
               (case when o.obs_kind = 'record_write' then 'write' else coalesce(o.app_access, 'unknown') end) as access
        from ops o
        left join transport_carriers p on p.trace_id = o.trace_id
          and p.span_id = o.parent_span_id and o.app_protocol = 'http'
        where (o.app_protocol is not null or o.obs_kind = 'record_write')
          and not coalesce(o.app_protocol_call, false)
          and (o.pair_id is null or o.app_side is distinct from 'server')
          and o.tool_side is distinct from 'server'
          and p.span_id is null)`,
      // The call an operation ran in: the innermost call that contains it in time.
      sql`op_call as (
        select distinct on (c.trace_id, c.span_id) c.*, k.call_key
        from op_child c
        join keyed k on k.trace_id = c.trace_id and k.span_id <> c.span_id
          and k.started_at <= c.started_at and k.ended_at >= c.ended_at
        order by c.trace_id, c.span_id, k.started_at desc, k.span_id)`,
      sql`call_access as (
        select trace_id, call_key, bool_or(access = 'write') as writes,
               bool_and(access = 'read') as all_read
        from op_call group by trace_id, call_key)`,
    );
  }
  if (parts.agent !== undefined) {
    ctes.push(
      // The agent turn spans of the range (latest version, the one-hop sub-agent rule), to give each call its agent.
      sql`agent_all as (${latestVersionOf(
        sql`select * from span where ${siblingsNarrow} and turn_kind = 'agent'`,
        sql`n.*`,
      )})`,
      sql`agent_turns as materialized (
        select ${agentIdSql("t")} as agent, t.trace_id, t.started_at, t.ended_at
        from agent_all t where ${agentTurnSpan("t")})`,
      // The agent of each call: the innermost agent turn that contains it in time.
      sql`call_agent as materialized (
        select distinct on (b.trace_id, b.call_key) b.trace_id, b.call_key, t.agent
        from calls_base b
        join agent_turns t on t.trace_id = b.trace_id and t.started_at <= b.started_at
          and t.ended_at >= coalesce(b.ended_at, b.started_at)
        order by b.trace_id, b.call_key, t.started_at desc)`,
    );
  }
  const access = parts.operations
    ? sql`(case when a.writes then 'write'
                when a.writes is null then (case when b.declared_op is null then 'unknown' when b.declared_op = 'read' then 'read' else 'write' end)
                when a.all_read then 'read' else 'unknown' end)`
    : sql`null::text`;
  if (parts.user) {
    // Users of the traces whose calls name none themselves.
    ctes.push(
      sql`carriers as materialized (
        select trace_id, span_id, started_at, ended_at, end_user_ref
        from ${span}
        where ${siblingsNarrow} and end_user_ref is not null
          and ${latestSpan("span", chain, "probe")}
          and exists (select 1 from calls_base where own_user is null))`,
      sql`trace_users as materialized (
        select trace_id, count(distinct end_user_ref)::int as n, min(end_user_ref) as one
        from carriers group by trace_id)`,
    );
  }
  const user = parts.user
    ? sql`coalesce(b.own_user, (case when u.n = 1 then u.one when u.n > 1 then ${innermostUserSql(
        sql`select k.span_id, k.end_user_ref, k.started_at, k.ended_at from carriers k
            where k.trace_id = b.trace_id and k.started_at <= b.started_at and k.ended_at >= b.ended_at`,
      )} end))`
    : sql`null::text`;
  const agentJoin =
    parts.agent === undefined
      ? sql``
      : sql`join call_agent ag on ag.trace_id = b.trace_id and ag.call_key = b.call_key
          and ag.agent = ${parts.agent}`;
  const columns = callColumns(parts, access, user);
  const accessJoin = parts.operations
    ? sql`left join call_access a on a.trace_id = b.trace_id and a.call_key = b.call_key`
    : sql``;
  const userJoin = parts.user
    ? sql`left join trace_users u on u.trace_id = b.trace_id`
    : sql``;
  ctes.push(sql`calls as (
      select ${columns}
      from calls_base b
      ${agentJoin}
      ${accessJoin}
      ${userJoin})`);
  return sql.join(ctes, sql`, `);
}

/**
 * Runs a whole-window read with nested loops off: the planner cannot count the CTEs these reads
 * join and picks a nested loop that rescans a CTE per row. For window aggregates and step 2a of
 * {@link agentHeads} only; never wrap a page read in it (a page needs the nested loop).
 */
async function withoutNestedLoops<T>(
  tx: TenantTx,
  read: () => Promise<T>,
): Promise<T> {
  await tx.execute(sql`set local enable_nestloop = off`);
  await tx.execute(sql`set local jit = off`);
  try {
    return await read();
  } finally {
    await tx.execute(sql`reset enable_nestloop`);
    await tx.execute(sql`reset jit`);
  }
}

/** The narrowing of a window read: chain, window, agent and user, on `received_at` and the partial index of tool spans. */
function sliceNarrow(chain: LedgerContext, query: SpanSlice): SQL {
  return and(...spanSliceFilters(chain, query)) ?? sql`true`;
}

/** The narrowing of a read of known traces: the chain and the trace ids. */
function tracesNarrow(chain: LedgerContext, traceIds: readonly string[]): SQL {
  return sql`${chainSql(chain)} and trace_id in (${sql.join(
    traceIds.map((t) => sql`${t}`),
    sql`, `,
  )})`;
}

// ---------------------------------------------------------------------------------------------
// Users
// ---------------------------------------------------------------------------------------------

interface TotalsRow {
  calls: number;
  failures: number;
  remoteCalls: number;
  lastCallAt: string | null;
}

/** Wire form of a totals row; `lastCallAt` as the database prints it becomes ISO 8601. */
function toTotals(row: TotalsRow | undefined): ActionTotals {
  const calls = row?.calls ?? 0;
  const remoteCalls = row?.remoteCalls ?? 0;
  return {
    calls,
    failures: row?.failures ?? 0,
    remoteCalls,
    localCalls: calls - remoteCalls,
    lastCallAt:
      row?.lastCallAt == null ? null : new Date(row.lastCallAt).toISOString(),
  };
}

/** Decoded cursor of a user page: (calls, user) of the last row and the ledger bound of the first page. */
function decodeUsersCursor(cursor: string) {
  const { count: n, key, asOf } = decodeCountCursor(cursor);
  return { n, user: key, asOf };
}

const totalsJson = z.object({
  calls: z.number(),
  failures: z.number(),
  remoteCalls: z.number(),
  lastCallAt: z.string().nullable(),
});
const usersJson = z.object({
  rows: z.array(totalsJson.extend({ userRef: z.string() })),
  unattributed: totalsJson,
  all: totalsJson.extend({ users: z.number() }).nullable(),
  byTool: z
    .array(
      z.object({
        toolName: z.string(),
        calls: z.number(),
        failures: z.number(),
      }),
    )
    .nullable(),
});

/** SQL of the totals of a group of rows of the CTE `calls` (`alias` is the table alias). */
const totalsSql = (alias: string) => {
  const a = sql.raw(alias);
  return sql`count(*)::int as "calls", (count(*) filter (where ${a}.failed))::int as "failures", (count(*) filter (where ${a}.remote))::int as "remoteCalls", (max(${a}.started_at_text::timestamptz))::text as "lastCallAt"`;
};

/**
 * The latest arrival of the environment, in milliseconds (rounded up): spans that arrive after it
 * are not in a paged read. It is a bound on `received_at`, so it narrows on the same index as the
 * window.
 */
async function arrivalHead(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<number> {
  const [row] = await tx.execute<{ head: number | null }>(
    sql`select ceil(extract(epoch from max(received_at)) * 1000)::float8 as head from ${span} where ${chainSql(chain)}`,
  );
  return row?.head ?? 0;
}

/**
 * Users of the environment `chain` with their calls and failures in the slice, most calls first
 * (keyset on calls, then user), plus the unattributed bucket. The cursor carries the latest arrival of
 * the first page: later pages ignore spans that arrived after it, so the order holds.
 * The logical calls are computed once (one CTE, one statement); the whole-slice `summary` is only
 * computed on the first page (no cursor): later pages have `summary: null`.
 */
export async function listActionUsers(
  tx: TenantTx,
  chain: LedgerContext,
  query: ActionUsersQuery,
): Promise<ActionUsersPage> {
  const unavailable = await unavailableActions(tx, chain, true);
  if (unavailable !== null) {
    return {
      items: [],
      nextCursor: null,
      summary: null,
      unattributed: null,
      unavailable,
    };
  }
  const after =
    query.cursor === undefined ? null : decodeUsersCursor(query.cursor);
  const asOf = after?.asOf ?? (await arrivalHead(tx, chain));
  const narrow = sql`${sliceNarrow(chain, query)} and received_at < to_timestamp(${asOf + 1} / 1000.0)`;
  const cte = sql.raw("calls");
  const havingAfter =
    after === null
      ? sql``
      : sql`having (count(*) < ${after.n} or (count(*) = ${after.n} and c.user_ref > ${after.user}))`;
  const first = after === null;
  const rowsSql = sql`(select coalesce(json_agg(r), '[]'::json) from (select c.user_ref as "userRef", ${totalsSql("c")} from ${cte} c where c.user_ref is not null group by c.user_ref ${havingAfter} order by count(*) desc, c.user_ref limit ${query.limit + 1}) r)`;
  const unattributedSql = sql`(select row_to_json(t) from (select ${totalsSql("c")} from ${cte} c where c.user_ref is null) t)`;
  const allSql = first
    ? sql`(select row_to_json(t) from (select ${totalsSql("c")}, count(distinct c.user_ref)::int as "users" from ${cte} c) t)`
    : sql`null::json`;
  const byToolSql = first
    ? sql`(select coalesce(json_agg(t), '[]'::json) from (select c.tool_name as "toolName", count(*)::int as "calls", (count(*) filter (where c.failed))::int as "failures" from ${cte} c group by c.tool_name order by count(*) desc, c.tool_name limit ${TOP_TOOLS}) t)`
    : sql`null::json`;
  const [row] = await withoutNestedLoops(tx, () =>
    tx.execute(sql`
    with ${callsCtes(
      chain,
      narrow,
      { operations: false, user: true, counts: true, agent: query.agent },
      and(...spanWindowFilters(chain, query)) ?? sql`true`,
    )}
    select ${rowsSql} as rows, ${unattributedSql} as unattributed, ${allSql} as "all", ${byToolSql} as "byTool"`),
  );
  const data = usersJson.parse(row);
  const page = data.rows.slice(0, query.limit);
  const last = page.at(-1);
  return {
    summary:
      data.all === null || data.byTool === null
        ? null
        : {
            totals: toTotals(data.all),
            users: data.all.users,
            byTool: data.byTool,
          },
    items: page.map((r) => ({ userRef: r.userRef, ...toTotals(r) })),
    nextCursor:
      data.rows.length > query.limit && last
        ? encodeCountCursor(last.calls, last.userRef, asOf)
        : null,
    unattributed: toTotals(data.unattributed),
    unavailable: null,
  };
}

// ---------------------------------------------------------------------------------------------
// Calls
// ---------------------------------------------------------------------------------------------

/** Narrows an access as stored. */
function accessOf(access: string): OperationAccess {
  return ACCESS_VALUES.find((a) => a === access) ?? "unknown";
}

/** Narrows a side as stored (`client` or `server`). */
function isSide(side: string): side is ActionSide {
  return side === "client" || side === "server";
}

/** The keyset position `[received_at text, span ref]` of the last call of a page (ref `""`: the end of a scanned range); throws 400 on any other cursor. */
function decodeCallsCursor(cursor: string): { time: string; ref: string } {
  const { time, key: ref } = decodeTimeCursor(cursor);
  if (typeof ref !== "string") {
    throw createError({ statusCode: 400, statusMessage: "Invalid cursor" });
  }
  // An empty ref is the boundary after a scanned range: every row strictly older than `time`.
  return { time, ref };
}

/**
 * Rule 2 of `labelTrace` (`innermost`) in SQL over the user marks `containers`: latest start, then
 * earliest end, then lowest span id; null when they overlap without nesting and hold several users.
 */
const innermostUserSql = (
  containers: SQL,
): SQL => sql`(with uc as materialized (${containers})
  select best.end_user_ref
  from (select * from uc order by started_at desc, ended_at, span_id collate "C" limit 1) best
  where not exists (select 1 from uc where not (uc.ended_at >= best.ended_at or uc.ended_at = best.started_at))
     or (select count(distinct end_user_ref) from uc) = 1)`;

/**
 * The agent of the outer `span` row: the innermost agent turn span of its trace (`agentTurnSpan`,
 * latest version, received in the window) that contains it in time. The same rule as the
 * `agent_all` and `agent_turns` CTEs of `callsCtes`.
 */
const rowAgentSql = (window: Pick<SpanSlice, "from" | "to">): SQL => {
  const bounds = [
    sql` and a.received_at >= ${window.from}::timestamptz`,
    sql` and a.received_at < ${window.to}::timestamptz`,
  ];
  return sql`(
  select ${agentIdSql("t")}
  from (${latestVersionOf(
    sql`select * from span a where a.tenant_id = ${span.tenantId} and a.project_id = ${span.projectId}
        and a.environment_id = ${span.environmentId} and a.trace_id = ${span.traceId}
        and a.turn_kind = 'agent'${sql.join(bounds)}`,
    sql`n.*`,
  )}) t
  where ${agentTurnSpan("t")} and t.started_at <= ${span.startedAt} and t.ended_at >= ${span.endedAt}
  order by t.started_at desc limit 1)`;
};

/**
 * The head row of a logical call: not the server row that a client row of the same call holds.
 * Same pairing rule as `callsCtes` (the same `pair_id`; with no pair id, the client row of the same
 * name that contains it in time), as a per-row test over the latest versions of the trace's tool
 * rows, so a page of calls can be taken from the rows in order without building every call of the
 * window first. The outer guard runs the per-trace subquery only for rows that can need it: a
 * server row, or an unnamed row with no pair id that has a parent (a possible transport row).
 */
const IS_HEAD_ROW_SQL = sql`case
  when not (coalesce(${span.toolSide}, 'client') = 'server'
    or (${span.pairId} is null and coalesce(${span.toolName}, ${UNNAMED_TOOL}) = ${UNNAMED_TOOL}
        and ${span.parentSpanId} is not null)) then true
  else not exists (
  select 1 from (${latestVersionOf(
    sql`select * from span c where c.tenant_id = ${span.tenantId} and c.project_id = ${span.projectId}
        and c.environment_id = ${span.environmentId} and c.trace_id = ${span.traceId}
        and c.tool_kind is not null`,
    sql`n.span_id, coalesce(n.tool_side, 'client') as tool_side, n.tool_name, n.pair_id, n.parent_span_id, n.started_at, n.ended_at`,
  )}) c
  where c.span_id <> ${span.spanId}
    and ((coalesce(${span.toolSide}, 'client') = 'server' and c.tool_side = 'client'
          and ((${span.pairId} is not null and c.pair_id = ${span.pairId})
            or (${span.pairId} is null and ${twinMatchSql("c", "span", TWIN_COLUMNS)})))
      or (${span.pairId} is null and ${transportOfSql("span", "c", TWIN_COLUMNS)})))
end`;

const headRowsJson = z.array(
  z.object({
    trace_id: z.string(),
    span_id: z.string(),
    span_ref: z.string(),
    received_at: z.string(),
  }),
);

const callRowsJson = z.array(
  z.object({
    trace_id: z.string(),
    span_ref: z.string(),
    span_ids: z.array(z.string()),
    trace_ref: z.string(),
    started_at_text: z.string().nullable(),
    tool_name: z.string(),
    sides: z.string(),
    remote: z.boolean(),
    status: z.string().nullable(),
    duration_ms: z.number().nullable(),
    access: z.string().nullable(),
    user_ref: z.string().nullable(),
  }),
);

/** The titles the conversations of a page declared, by conversation key (one probe of `span_conversation_idx` per key). */
async function conversationTitles(
  tx: TenantTx,
  chain: LedgerContext,
  keys: readonly string[],
): Promise<Map<string, string>> {
  if (keys.length === 0) return new Map();
  const rows = z
    .array(z.object({ key: z.string(), title: z.string().nullable() }))
    .parse(
      await tx.execute(sql`
        select k.key as key, (select conversation_title from ${span}
                 where ${chainSql(chain)} and conversation_key = k.key and conversation_title is not null
                 limit 1) as title
        from (values ${sql.join(
          keys.map((k) => sql`(${k}::text)`),
          sql`, `,
        )}) as k(key)`),
    );
  return new Map(
    rows.flatMap((r) => (r.title === null ? [] : [[r.key, r.title] as const])),
  );
}

/** Newest I1 rows that step 1 of {@link agentHeads} looks at, and the first and largest batch of step 2. */
const AGENT_TOP_ROWS = 2000;
const AGENT_FIRST_BATCH = 500;
const AGENT_MAX_BATCH = 32000;
/** Largest batch of the agent read of the unattributed bucket (`unattributed` with an agent), where each head row also costs the build of its call. */
const USER_AGENT_MAX_BATCH = 500;

/** A keyset position of the calls list: after the row `[time, ref]` in page order. */
interface KeysetPosition {
  time: string;
  ref: string;
}

/** Head rows read, and `resume`: where the next page starts when the budget ended the read before the page was full. */
interface HeadsRead {
  rows: z.infer<typeof headRowsJson>;
  resume: KeysetPosition | null;
}

type HeadsOf = (
  source: SQL,
  extra: SQL[],
  n: number,
  at?: KeysetPosition | null,
) => Promise<z.infer<typeof headRowsJson>>;

/**
 * The head rows of a page of the calls of one agent (no user), newest first, at most `n`, and
 * `resume`: when the budget ran out before the page was full, the arrival time of the scanned
 * boundary; the next page starts strictly below it.
 *
 * 1. Exact ordered read over the newest {@link AGENT_TOP_ROWS} I1 rows of the window (before the
 *    cursor): a page of a common agent is there, in a few ms.
 * 2. Else, in batches that grow by 4 up to `maxBatch` ({@link AGENT_MAX_BATCH}): (a) the newest tool rows of the
 *    window in a trace with an agent span of that agent that contains them in time (a superset of
 *    the exact test, `rowAgentSql`), with nested loops off; (b) the exact head rows among the
 *    traces and time range of the batch. Stops at `n` rows, when (a) runs out, or when the largest
 *    batch does not fill the page (a short page with `resume`, never a lost one).
 * The exact per-row agent test runs in every step.
 */
async function agentHeads(
  tx: TenantTx,
  chain: LedgerContext,
  window: Pick<SpanSlice, "from" | "to">,
  cursorTime: string | null,
  agent: string,
  n: number,
  headsOf: HeadsOf,
  maxBatch: number = AGENT_MAX_BATCH,
): Promise<HeadsRead> {
  const inWindow = (alias: string): SQL[] => [
    sql`${sql.raw(alias)}.received_at >= ${window.from}::timestamptz`,
    sql`${sql.raw(alias)}.received_at < ${window.to}::timestamptz`,
  ];
  const inChainOf = (alias: string): SQL => {
    const a = sql.raw(alias);
    return sql`${a}.tenant_id = ${chain.tenantId} and ${a}.project_id = ${chain.projectId} and ${a}.environment_id = ${chain.environmentId}`;
  };
  // Step 1.
  const top = await headsOf(
    sql`(select * from ${span} where ${and(...spanWindowFilters(chain, window))} and ${activityPredicate}
          ${cursorTime === null ? sql`` : sql`and received_at <= ${cursorTime}::timestamptz`}
          order by received_at desc, span_ref desc limit ${AGENT_TOP_ROWS}) ${span}`,
    [],
    n,
  );
  if (top.length >= n) return { rows: top, resume: null };
  // Step 2.
  const found: z.infer<typeof headRowsJson> = [];
  let batch = AGENT_FIRST_BATCH;
  let bound: SQL | null =
    cursorTime === null
      ? null
      : sql`s.received_at <= ${cursorTime}::timestamptz`;
  let below: string | null = null;
  for (;;) {
    const candidates = z
      .array(z.object({ trace_id: z.string(), received_at: z.string() }))
      .parse(
        await withoutNestedLoops(tx, () =>
          tx.execute(sql`
            select s.trace_id, s.received_at::text as received_at
            from span s
            join (select distinct m.trace_id, m.started_at, m.ended_at from span m
                  where ${and(inChainOf("m"), ...inWindow("m"))}
                    and m.turn_kind = 'agent' and ${agentIdSql("m")} = ${agent}) t
              on t.trace_id = s.trace_id and t.started_at <= s.started_at and t.ended_at >= s.ended_at
            where ${and(inChainOf("s"), ...inWindow("s"))} and ${activityPredicate}
              and s.tool_kind is not null ${bound === null ? sql`` : sql`and ${bound}`}
            order by s.received_at desc
            fetch first ${batch} rows with ties`),
        ),
      );
    const last = candidates.at(-1);
    if (last === undefined) return { rows: found, resume: null };
    // One parameter for the whole trace list, however long it is.
    const traces = JSON.stringify([
      ...new Set(candidates.map((c) => c.trace_id)),
    ]);
    found.push(
      ...(await headsOf(
        sql`${span}`,
        [
          chainSql(chain),
          sql`${span.traceId} in (select jsonb_array_elements_text(${traces}::jsonb))`,
          sql`${span.receivedAt} >= ${last.received_at}::timestamptz`,
          ...(below === null
            ? []
            : [sql`${span.receivedAt} < ${below}::timestamptz`]),
        ],
        n - found.length,
      )),
    );
    if (found.length >= n || candidates.length < batch)
      return { rows: found, resume: null };
    if (batch >= maxBatch)
      return { rows: found, resume: { time: last.received_at, ref: "" } };
    below = last.received_at;
    bound = sql`s.received_at < ${last.received_at}::timestamptz`;
    batch = Math.min(batch * 4, maxBatch);
  }
}

type TraceLabels = Awaited<ReturnType<typeof labelTraces>>;
type CallRow = z.infer<typeof callRowsJson>[number];

/** The cursor after `last` (a full page), else after the resume point of a spent read, else null. */
function nextCallsCursor(
  last: { received_at: string; span_ref: string } | null,
  resume: KeysetPosition | null,
): string | null {
  const cursorOf = encodeTimeCursor;
  if (last !== null) return cursorOf(last.received_at, last.span_ref);
  return resume === null ? null : cursorOf(resume.time, resume.ref);
}

/** The labels of the traces, loaded in parts of {@link MAX_TRACES_PER_LOAD}. */
async function labelAllTraces(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: string[],
): Promise<TraceLabels> {
  const labeled: TraceLabels = new Map();
  for (let i = 0; i < traceIds.length; i += MAX_TRACES_PER_LOAD) {
    const part = await labelTraces(
      tx,
      chain,
      traceIds.slice(i, i + MAX_TRACES_PER_LOAD),
    );
    for (const [id, t] of part) labeled.set(id, t);
  }
  return labeled;
}

/** The API item of a head row `h` and its built `call`, placed in its turn and conversation. */
function actionCallOf(
  chain: LedgerContext,
  h: { trace_id: string; span_ref: string; received_at: string },
  call: CallRow,
  place: {
    agentId: string | null;
    turnSpanId: string | null;
    conversationKey: string | null;
  },
  titles: Map<string, string | null>,
): ActionCall {
  const { agentId, turnSpanId, conversationKey } = place;
  return {
    id: h.span_ref,
    span: { traceRef: call.trace_ref, spanRef: h.span_ref },
    toolName: call.tool_name,
    status: call.status,
    remote: call.remote,
    sides: call.sides.split(",").filter(isSide),
    userRef: call.user_ref,
    agentId,
    conversationRef:
      conversationKey === null
        ? null
        : conversationRefOf(chain.environmentId, conversationKey),
    conversationKey,
    conversationTitle:
      conversationKey === null ? null : (titles.get(conversationKey) ?? null),
    turnRef:
      turnSpanId === null
        ? null
        : turnRefOf({ traceId: h.trace_id, spanId: turnSpanId }),
    occurredAt: new Date(call.started_at_text ?? h.received_at).toISOString(),
    access: call.access === null ? null : accessOf(call.access),
    durationMs: call.duration_ms === null ? null : Math.round(call.duration_ms),
  };
}

/** The user (`user_ref`) of each call of the traces, by `trace|span id` of each of its rows. */
async function callUsers(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Map<string, string | null>> {
  const users = new Map<string, string | null>();
  for (let i = 0; i < traceIds.length; i += MAX_TRACES_PER_LOAD) {
    const narrow = tracesNarrow(
      chain,
      traceIds.slice(i, i + MAX_TRACES_PER_LOAD),
    );
    const part = z
      .array(
        z.object({
          trace_id: z.string(),
          span_ids: z.array(z.string()),
          user_ref: z.string().nullable(),
        }),
      )
      .parse(
        await tx.execute(sql`
          with ${callsCtes(chain, narrow, { operations: false, user: true }, narrow)}
          select trace_id, span_ids, user_ref from calls`),
      );
    for (const c of part)
      for (const id of c.span_ids) users.set(`${c.trace_id}|${id}`, c.user_ref);
  }
  return users;
}

/** Head rows a user scope reads per round: the first, the largest, and the budget of one request. */
const USER_HEADS_FIRST = 100;
const USER_HEADS_MAX = 3200;
const USER_HEADS_BUDGET = 5000;

/**
 * The first `n` head rows of `headsOf`, in page order after `from`, whose call has the user asked
 * for (`query.user`) or none (`query.unattributed`). The user of a call is that of `callsCtes`
 * (`user_ref`): rows are read in rounds that grow, the calls of their traces are built and the
 * matching rows kept, until `n` are kept or the source is spent. With a `budget` of rows to read,
 * the read stops when it is spent and `resume` is the position of the last row read: the next
 * page starts right after it (no row twice, none lost; a short page with `resume` is valid).
 * For a user, the rows are narrowed to the traces that name it first.
 */
async function matchingHeads(
  tx: TenantTx,
  chain: LedgerContext,
  query: ActionCallsQuery,
  headsOf: HeadsOf,
  read: {
    source: SQL;
    extra: SQL[];
    n: number;
    from: KeysetPosition | null;
    budget?: number;
  },
): Promise<HeadsRead> {
  const kept: z.infer<typeof headRowsJson> = [];
  const narrow = spanSliceFilters(chain, { ...query, agent: undefined });
  /** Whether a call user is the asked one: the user, or none for the unattributed bucket. */
  const isAsked = (u: string | null | undefined): boolean =>
    u !== undefined &&
    (query.user !== undefined ? u === query.user : u === null);
  let at = read.from;
  let round = Math.max(read.n, USER_HEADS_FIRST);
  let spent = 0;
  for (;;) {
    const rows = await headsOf(
      read.source,
      [...read.extra, ...narrow],
      round,
      at,
    );
    spent += rows.length;
    const users = await callUsers(tx, chain, [
      ...new Set(rows.map((h) => h.trace_id)),
    ]);
    kept.push(
      ...rows.filter((h) => isAsked(users.get(`${h.trace_id}|${h.span_id}`))),
    );
    const last = rows.at(-1);
    if (kept.length >= read.n || rows.length < round || last === undefined)
      return { rows: kept.slice(0, read.n), resume: null };
    at = { time: last.received_at, ref: last.span_ref };
    if (read.budget !== undefined && spent >= read.budget)
      return { rows: kept, resume: at };
    round = Math.min(round * 4, USER_HEADS_MAX);
  }
}

/**
 * The head rows of a page of calls. A user (with or without an agent): narrowed by the user's
 * traces, with the agent tested per row, and kept by the user of their call. The unattributed bucket
 * with an agent: narrowed by the agent first, then kept by the user of the call. Otherwise by the
 * slice alone.
 */
async function readCallHeads(
  tx: TenantTx,
  chain: LedgerContext,
  query: ActionCallsQuery,
  after: KeysetPosition | null,
  headsOf: HeadsOf,
): Promise<HeadsRead> {
  const afterTime = after === null ? null : after.time;
  const userScope = query.user !== undefined || query.unattributed === true;
  const want = query.limit + 1;
  let read: HeadsRead;
  if (query.agent !== undefined && query.user === undefined) {
    // Narrow by the agent first; for the unattributed bucket the rows it finds are then kept by the user of their call.
    const scoped: HeadsOf = userScope
      ? async (source, extra, n, at) =>
          (
            await matchingHeads(tx, chain, query, headsOf, {
              source,
              extra,
              n,
              from: at === undefined ? after : at,
            })
          ).rows
      : headsOf;
    read = await agentHeads(
      tx,
      chain,
      query,
      afterTime,
      query.agent,
      want,
      scoped,
      userScope ? USER_AGENT_MAX_BATCH : AGENT_MAX_BATCH,
    );
  } else if (userScope) {
    read = await matchingHeads(tx, chain, query, headsOf, {
      source: sql`${span}`,
      extra: [],
      n: want,
      from: after,
      budget: USER_HEADS_BUDGET,
    });
  } else {
    const rows = await headsOf(
      sql`${span}`,
      spanSliceFilters(chain, query),
      want,
    );
    read = { rows, resume: null };
  }
  return read;
}

/**
 * Logical calls of the environment `chain`, newest first (keyset on the arrival of the call's
 * head row, then its span ref), for a user (`user`), the unattributed bucket (`unattributed`) or
 * all. An unknown user gives an empty page.
 *
 * Two steps, both narrowed: the page of head rows comes straight from the window index, in order,
 * (for a user scope, kept by the user of their call); then the calls of the traces of that page (and only those) are
 * built, and the traces are labelled for the conversation and the turn of each call.
 */
export async function listActionCalls(
  tx: TenantTx,
  chain: LedgerContext,
  query: ActionCallsQuery,
): Promise<ActionCallPage> {
  const unavailable = await unavailableActions(
    tx,
    chain,
    query.user !== undefined || query.unattributed === true,
  );
  if (unavailable !== null) {
    return { items: [], nextCursor: null, unavailable };
  }
  const after =
    query.cursor === undefined ? null : decodeCallsCursor(query.cursor);
  const window = { from: query.from, to: query.to };
  /** The filters every head row passes, whatever the path: the exact tests, run per row; keyset after `at`. */
  const commonAfter = (at: { time: string; ref: string } | null): SQL[] => [
    sql`${span.toolKind} is not null`,
    IS_TOOL_ROW_SQL,
    // Latest version of this row. A per-row test, not `latestVersionOf`: that helper sorts the whole
    // narrowed set, and a page is read in order and stops at the limit.
    latestSpan("span", chain),
    IS_HEAD_ROW_SQL,
    ...(at === null
      ? []
      : [
          keysetAfter(
            [sql`${span.receivedAt}`, sql`${span.spanRef}`],
            [sql`${at.time}::timestamptz`, sql`${at.ref}`],
            "desc",
          ),
        ]),
    ...(query.agent === undefined
      ? []
      : [sql`${rowAgentSql(window)} = ${query.agent}`]),
  ];
  /** The head rows of `source` (the table or a derived table named `span`) in page order. */
  const headsOf = async (
    source: SQL,
    extra: SQL[],
    n: number,
    at: { time: string; ref: string } | null = after,
  ): Promise<z.infer<typeof headRowsJson>> =>
    headRowsJson.parse(
      await tx.execute(sql`
        select ${span.traceId} as trace_id, ${span.spanId} as span_id, ${span.spanRef} as span_ref,
               ${span.receivedAt}::text as received_at
        from ${source}
        where ${and(...extra, ...commonAfter(at))}
        order by ${desc(span.receivedAt)}, ${desc(span.spanRef)}
        limit ${n}`),
    );
  const read = await readCallHeads(tx, chain, query, after, headsOf);
  const heads = read.rows;
  const page = heads.slice(0, query.limit);
  const last = page.at(-1);
  const nextCursor = nextCallsCursor(
    heads.length > query.limit && last !== undefined ? last : null,
    read.resume,
  );
  if (page.length === 0) return { items: [], nextCursor, unavailable: null };

  const traceIds = [...new Set(page.map((h) => h.trace_id))];
  const calls = callRowsJson.parse(
    await tx.execute(sql`
      with ${callsCtes(chain, tracesNarrow(chain, traceIds), { operations: true, user: true }, tracesNarrow(chain, traceIds))}
      select trace_id, span_ref, span_ids, trace_ref, started_at_text, tool_name, sides, remote,
             status, duration_ms, access, user_ref
      from calls`),
  );
  const callOf = new Map(
    calls.flatMap((c) => c.span_ids.map((id) => [`${c.trace_id}|${id}`, c])),
  );
  const labeled = await labelAllTraces(tx, chain, traceIds);
  const keys = new Set<string>();
  const items: ActionCall[] = [];
  const places = page.flatMap((h) => {
    const call = callOf.get(`${h.trace_id}|${h.span_id}`);
    if (call === undefined) return [];
    const label = labeled.get(h.trace_id)?.labels.spans.get(h.span_id);
    const turnSpanId = label?.turn.value ?? null;
    const conversationKey = label?.conversation.value ?? null;
    if (conversationKey !== null) keys.add(conversationKey);
    return [{ h, call, turnSpanId, conversationKey }];
  });
  const titles = await conversationTitles(tx, chain, [...keys]);
  for (const { h, call, turnSpanId, conversationKey } of places) {
    const agentId =
      labeled
        .get(h.trace_id)
        ?.labels.turns.find((t) => t.turnSpanId === turnSpanId)?.agent ?? null;
    items.push(
      actionCallOf(
        chain,
        h,
        call,
        { agentId, turnSpanId, conversationKey },
        titles,
      ),
    );
  }
  return { items, nextCursor, unavailable: null };
}

// ---------------------------------------------------------------------------------------------
// Tools
// ---------------------------------------------------------------------------------------------

const toolRowsJson = z.array(
  z.object({
    tool_name: z.string(),
    calls: z.number(),
    failures: z.number(),
    reads: z.number(),
    writes: z.number(),
    unknown: z.number(),
    median_ms: z.number().nullable(),
    p95_ms: z.number().nullable(),
    tool_count: z.number(),
  }),
);
const targetRowsJson = z.array(
  z.object({
    tool_name: z.string(),
    protocol: z.enum(["http", "db", "mcp"]),
    method: z.string().nullable(),
    host: z.string().nullable(),
    system: z.string().nullable(),
    target: z.string().nullable(),
    template_derived: z.boolean(),
    calls: z.number(),
    access: z.enum(ACCESS_VALUES),
    target_count: z.number(),
  }),
);

/** The window of a per-tool read, as ISO strings. */
function windowOfQuery(query: { from: string; to: string }) {
  return {
    from: new Date(query.from).toISOString(),
    to: new Date(query.to).toISOString(),
  };
}

/**
 * A tool row of the alias `alias` that can belong to a call named `toolName`: a row with that name, or
 * with no name for the unnamed tool (the call takes `UNNAMED_TOOL` when none of its rows has a name).
 */
function namedToolRow(alias: string, toolName: string): SQL {
  const name = sql.raw(`${alias}.tool_name`);
  const kind = sql.raw(`${alias}.tool_kind`);
  return toolName === UNNAMED_TOOL
    ? sql`${kind} is not null and (${name} is null or ${name} = ${toolName})`
    : sql`${kind} is not null and ${name} = ${toolName}`;
}

/**
 * The CTEs of the per-tool reads: the calls of the window of `agent`, with their operations. With
 * `toolName` the read narrows to the traces that hold a tool row of that name in the window, before
 * any dedup, pairing or join (a call named X has a row named X, and a call never crosses traces), so
 * the calls of the other tools of the window are never built.
 */
function toolCallsCtes(
  chain: LedgerContext,
  window: { from: string; to: string },
  agent: string | undefined,
  toolName?: string,
): SQL {
  // The agent is not in the narrowing: `call_agent` filters it, and a candidate-trace probe would
  // run the turn-span test twice over the window.
  const slice = sliceNarrow(chain, window);
  if (toolName === undefined) {
    return callsCtes(
      chain,
      slice,
      { operations: true, user: false, agent, slim: true },
      slice,
    );
  }
  const candidates = sql`select distinct trace_id from (${traceIdsWhere(chain, window, (m) => namedToolRow(m, toolName))}) c`;
  return callsCtes(
    chain,
    slice,
    { operations: true, user: false, agent, slim: true, candidates },
    slice,
  );
}

/**
 * SELECT of the destinations of tools over the CTEs of {@link toolCallsCtes}: one line per distinct
 * (protocol, method, host, system, template) of a tool, most calls first, positions `offset + 1` to
 * `offset + limit` (of one tool when `toolName` is given, of each tool otherwise). An operation
 * belongs to the innermost call that contains it in time, whichever row of the pair it ran under.
 * An MCP pair is one call: its server row is left out. Protocol calls and the model transport are
 * not destinations of the tool.
 */
function targetsSelect(page: {
  toolName?: string;
  offset: number;
  limit: number;
}): SQL {
  const host = sql`(case when o.app_protocol = 'mcp' then o.app_server else o.app_host end)`;
  return sql`
      select tool_name, protocol, method, host, system, target, template_derived, calls, access, target_count, pos
      from (
        select c.tool_name as tool_name, o.app_protocol as protocol, o.app_operation as method, ${host} as host,
               o.app_system as system, o.target as target,
               coalesce(bool_or(o.app_template_derived), false) as template_derived,
               count(*)::int as calls,
               case when bool_or(o.access = 'write') then 'write'
                    when bool_and(o.access = 'read') then 'read' else 'unknown' end as access,
               (count(*) over (partition by c.tool_name))::int as target_count,
               row_number() over (partition by c.tool_name order by count(*) desc, o.app_protocol, o.app_operation, ${host}, o.target, o.app_system, coalesce(bool_or(o.app_template_derived), false)) as pos
        from op_call o
        join calls c on c.trace_id = o.trace_id and c.call_key = o.call_key
        where o.app_protocol is not null
          ${page.toolName === undefined ? sql`` : sql`and c.tool_name = ${page.toolName}`}
        group by c.tool_name, o.app_protocol, o.app_operation, ${host}, o.app_system, o.target
      ) x
      where pos > ${page.offset} and pos <= ${page.offset + page.limit}`;
}

const toTarget = (t: z.infer<typeof targetRowsJson>[number]): ToolTarget => ({
  protocol: t.protocol,
  method: t.method,
  host: t.host,
  system: t.system,
  target: t.target,
  templateDerived: t.template_derived,
  calls: t.calls,
  access: t.access,
});

/**
 * Per tool, in the window: logical calls (a pair counts once) with what they did (reads, writes,
 * `unknown`), failures, median and p95 duration (percentile_cont over the calls of the window) and
 * the first endpoints and tables its operations reached (the rest through
 * {@link listToolTargets}). The model transport is left out. The window is on the arrival of the
 * tool spans.
 */
export async function listToolStats(
  tx: TenantTx,
  chain: LedgerContext,
  query: ToolStatsQuery,
): Promise<ToolStatsPage> {
  const window = windowOfQuery(query);
  const unavailable = await unavailableActions(tx, chain, false);
  if (unavailable !== null) {
    return { window, items: [], toolCount: 0, nextOffset: null, unavailable };
  }
  // One statement: the calls are built once and feed the stats and the first targets of each tool.
  const [row] = await withoutNestedLoops(tx, () =>
    tx.execute(sql`
    with ${toolCallsCtes(chain, window, query.agent)}
    select
      (select coalesce(json_agg(t order by t.calls desc, t.tool_name), '[]'::json) from (
        select tool_name,
               count(*)::int as calls,
               (count(*) filter (where failed))::int as failures,
               (count(*) filter (where access = 'read'))::int as reads,
               (count(*) filter (where access = 'write'))::int as writes,
               (count(*) filter (where access = 'unknown'))::int as unknown,
               percentile_cont(0.5) within group (order by duration_ms) as median_ms,
               percentile_cont(0.95) within group (order by duration_ms) as p95_ms,
               (count(*) over ())::int as tool_count
        from calls
        group by tool_name
        order by calls desc, tool_name
        limit ${MAX_TOOLS} offset ${query.offset}) t) as tools,
      (select coalesce(json_agg(x order by x.tool_name, x.pos), '[]'::json)
       from (${targetsSelect({ offset: 0, limit: MAX_TARGETS_PER_TOOL })}) x) as targets`),
  );
  const parsed = z
    .object({ tools: toolRowsJson, targets: targetRowsJson })
    .parse(row);
  const { tools, targets } = parsed;
  const byTool = new Map<string, { list: ToolTarget[]; total: number }>();
  for (const t of targets) {
    const entry = byTool.get(t.tool_name) ?? {
      list: [],
      total: t.target_count,
    };
    entry.list.push(toTarget(t));
    byTool.set(t.tool_name, entry);
  }
  return {
    window,
    toolCount: tools[0]?.tool_count ?? 0,
    nextOffset:
      query.offset + tools.length < (tools[0]?.tool_count ?? 0)
        ? query.offset + tools.length
        : null,
    unavailable: null,
    items: tools.map((t) => ({
      toolName: t.tool_name,
      calls: t.calls,
      failures: t.failures,
      reads: t.reads,
      writes: t.writes,
      unknown: t.unknown,
      duration: {
        medianMs: t.median_ms === null ? null : Math.round(t.median_ms),
        p95Ms: t.p95_ms === null ? null : Math.round(t.p95_ms),
      },
      targets: byTool.get(t.tool_name)?.list ?? [],
      targetCount: byTool.get(t.tool_name)?.total ?? 0,
    })),
  };
}

/**
 * The destinations of one tool beyond the first ones {@link listToolStats} embeds: a page of
 * `limit` lines from `offset`, most calls first, in the same window and agent (none is
 * unreachable).
 */
export async function listToolTargets(
  tx: TenantTx,
  chain: LedgerContext,
  query: ToolTargetsQuery,
): Promise<ToolTargetsPage> {
  const window = windowOfQuery(query);
  const rows = targetRowsJson.parse(
    await withoutNestedLoops(tx, () =>
      tx.execute(sql`
      with ${toolCallsCtes(chain, window, query.agent, query.toolName)}
      ${targetsSelect({ toolName: query.toolName, offset: query.offset, limit: query.limit })}
      order by tool_name, pos`),
    ),
  );
  const total = rows[0]?.target_count ?? 0;
  const next = query.offset + query.limit;
  return {
    window,
    items: rows.map(toTarget),
    targetCount: total,
    nextOffset: next < total ? next : null,
  };
}
