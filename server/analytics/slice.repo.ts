import { MAX_AGENT_HOPS } from "../trace/label";
import { notFound } from "../errors";
import { eq, gte, lt, sql, type SQL } from "drizzle-orm";
import type { PgColumn } from "drizzle-orm/pg-core";
import type { AgentRef } from "#shared/agent-read";
import type { MetricsQuery } from "#shared/metrics";
import { span } from "../db/schema";
import { atOrAfterFloor, receivedAtOrAfterFloor } from "../db/ledger-floor";
import type { LedgerContext } from "../ledger";
import { dbOf, Tx, type TenantTx } from "../utils/tenant";

/**
 * Filters that pin a table with the chain-key columns to the environment `chain`. A table with
 * `received_at` (`span`, `span_text`) is also cut at the ledger retention floor of the environment.
 */
export function inChain(
  table: {
    tenantId: PgColumn;
    projectId: PgColumn;
    environmentId: PgColumn;
    receivedAt?: PgColumn;
  },
  chain: LedgerContext,
): SQL[] {
  const floor =
    table.receivedAt === undefined
      ? undefined
      : receivedAtOrAfterFloor(table.receivedAt, chain);
  return [
    eq(table.tenantId, chain.tenantId),
    eq(table.projectId, chain.projectId),
    eq(table.environmentId, chain.environmentId),
    ...(floor === undefined ? [] : [floor]),
  ];
}

/** The filters of an environment slice that read `span`: a window, an agent and an end user. */
export type SpanSlice = Pick<MetricsQuery, "from" | "to" | "agent"> & {
  /** The end user as received (`end_user_ref`). */
  user?: string;
};

/** An SQL alias (a constant of the caller, never user text) as a prefix of a column. */
const col = (alias: string, column: string): SQL =>
  sql.raw(`${alias}.${column}`);

/** The id of the agent of a turn span: its `agent_name`, else its `agent_key`. */
export function agentIdSql(alias: string): SQL {
  return sql`coalesce(${col(alias, "agent_name")}, ${col(alias, "agent_key")})`;
}

/**
 * The span of the alias `inner` is a sub-agent: walking up its parent chain (the latest version of each
 * parent), an agent span or a tool span comes before any step span. The SQL form of `isSubAgent` in
 * `labelTrace`: the walk stops at a step span, at a span with no parent, at a parent that is not in the trace
 * or after `MAX_AGENT_HOPS` hops, and the span is then no sub-agent. A tool span is a span with `tool_kind` (the
 * unpacker sets it whenever it sets `tool_name`). `tenant`, `project` and `environment` are the chain, as SQL.
 */
export function subAgentSql(
  inner: string,
  tenant: SQL,
  project: SQL,
  environment: SQL,
): SQL {
  const i = (c: string) => col(inner, c);
  return sql`(${i("parent_span_id")} is not null and exists (
    with recursive up(next, state, depth) as (
      select ${i("parent_span_id")}, 0, 0
      union all
      select p.parent_span_id,
             case when p.turn_kind = 'agent' or p.tool_kind is not null then 1
                  when p.step_name is not null then 2 else 0 end,
             u.depth + 1
      from up u cross join lateral (
        select p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
        from span p
        where p.tenant_id = ${tenant} and p.project_id = ${project} and p.environment_id = ${environment}
          and p.trace_id = ${i("trace_id")} and p.span_id = u.next
        order by p.seq desc nulls last limit 1) p
      where u.state = 0 and u.next is not null and u.depth < ${sql.raw(String(MAX_AGENT_HOPS))})
    select 1 from up where state = 1))`;
}

/**
 * THE definition of "turn span of an agent", for every SQL read: an agent span (`turn_kind =
 * 'agent'`, the first term of index I1, `span_activity_received_idx`) that is not a sub-agent
 * (`subAgentSql`, the ancestry rule of `labelTrace`). With `agent`, only the agent with that id
 * (`agentIdSql`). `alias` is the alias of the `span` row it tests.
 */
export function agentTurnSpan(alias: string, agent?: string): SQL {
  const a = (c: string) => col(alias, c);
  const sub = subAgentSql(
    alias,
    a("tenant_id"),
    a("project_id"),
    a("environment_id"),
  );
  return agent === undefined
    ? sql`(${a("turn_kind")} = 'agent' and not ${sub})`
    : sql`(${a("turn_kind")} = 'agent' and ${agentIdSql(alias)} = ${agent} and not ${sub})`;
}

/** A span of the alias `alias` that names the end user `user` (`end_user_ref`). */
export function endUserSpan(alias: string, user: string): SQL {
  return sql`${col(alias, "end_user_ref")} = ${user}`;
}

/** The window of a query as ISO strings, the form its SQL binds. */
export function isoWindow(query: { from: string; to: string }): {
  from: string;
  to: string;
} {
  return {
    from: new Date(query.from).toISOString(),
    to: new Date(query.to).toISOString(),
  };
}

/**
 * Filters of `span` for the chain and the window of `query`: `from` inclusive and `to` exclusive
 * on `received_at`, the time the span arrived (every window index of `span` leads with it).
 */
export function spanWindowFilters(
  chain: LedgerContext,
  query: Pick<MetricsQuery, "from" | "to">,
): SQL[] {
  return [
    ...inChain(span, chain),
    gte(span.receivedAt, new Date(query.from)),
    lt(span.receivedAt, new Date(query.to)),
  ];
}

/**
 * The SELECT of the trace ids of the spans of the chain and window of `query` (`from` and `to` as
 * set) that `matches` (it gets the alias `m` of the row); `columns` are the selected columns. Chain and window
 * narrow first, on the window index.
 */
export function traceIdsWhere(
  chain: LedgerContext,
  query: Partial<Pick<MetricsQuery, "from" | "to">>,
  matches: (alias: string) => SQL,
  columns = "m.trace_id",
): SQL {
  const window: SQL[] = [];
  if (query.from !== undefined)
    window.push(sql` and m.received_at >= ${query.from}::timestamptz`);
  if (query.to !== undefined)
    window.push(sql` and m.received_at < ${query.to}::timestamptz`);
  return sql`select ${sql.raw(columns)} from span m where m.tenant_id = ${chain.tenantId} and m.project_id = ${chain.projectId} and m.environment_id = ${chain.environmentId} and ${atOrAfterFloor("m", chain)}${sql.join(window)} and ${matches("m")}`;
}

/** An agent span of the agent `agent`, sub-agent or not: the cheap superset of {@link agentTurnSpan}, for candidate narrowing that the labelled turns refine. */
export function agentSpanOf(alias: string, agent: string): SQL {
  return sql`(${col(alias, "turn_kind")} = 'agent' and ${agentIdSql(alias)} = ${agent})`;
}

/**
 * "The trace of this span has a turn span of the agent `agent`": CANDIDATE traces, as {@link inTracesWhere}.
 * The agent spans of the window are narrowed first, behind an `offset 0` fence, and only those are tested for
 * being a sub-agent (`subAgentSql`), so the planner cannot price the parent walk into the join.
 */
export function inAgentTurnTraces(
  chain: LedgerContext,
  query: Partial<Pick<MetricsQuery, "from" | "to">>,
  traceId: SQL,
  agent: string,
): SQL {
  const spans = traceIdsWhere(
    chain,
    query,
    (m) =>
      sql`${col(m, "turn_kind")} = 'agent' and ${agentIdSql(m)} = ${agent}`,
    "m.trace_id, m.parent_span_id",
  );
  const sub = subAgentSql(
    "a",
    sql`${chain.tenantId}`,
    sql`${chain.projectId}`,
    sql`${chain.environmentId}`,
  );
  return sql`${traceId} in (select a.trace_id from (${spans} offset 0) a where not ${sub} group by a.trace_id)`;
}

/** "The trace of this span has a span matching `matches`": CANDIDATE traces ({@link traceIdsWhere}). */
export function inTracesWhere(
  chain: LedgerContext,
  query: Partial<Pick<MetricsQuery, "from" | "to">>,
  traceId: SQL,
  matches: (alias: string) => SQL,
): SQL {
  return sql`${traceId} in (${traceIdsWhere(chain, query, matches)})`;
}

/**
 * Filters of `span` for a slice: the chain key, the window and, when set, the agent and the end
 * user, each as a narrowing to the traces that hold a matching span (`inTracesWhere`).
 *
 * THESE ARE CANDIDATE TRACES, not the turns of the slice. A trace with several turns can match
 * through one and be read for another, and `end_user_ref` can sit on a non-turn span. A reader
 * that returns turns, or counts per turn, must run `labelTrace` on what it reads and keep only the
 * turns of the slice.
 */
export function spanSliceFilters(
  chain: LedgerContext,
  query: SpanSlice,
): SQL[] {
  const filters = spanWindowFilters(chain, query);
  const traceId = sql.raw("span.trace_id");
  const { agent, user } = query;
  if (agent !== undefined)
    filters.push(inAgentTurnTraces(chain, query, traceId, agent));
  if (user !== undefined)
    filters.push(
      inTracesWhere(chain, query, traceId, (m) => endUserSpan(m, user)),
    );
  return filters;
}

/** The `AgentRef` of an agent id; `serviceName` falls back to the id when no service is known. */
export function agentRefOf(
  id: string,
  serviceName: string | null,
  name: string | null,
): AgentRef {
  return { id, serviceName: serviceName ?? id, name };
}

/**
 * Throws NOT_FOUND unless the environment `chain` has a turn span of the agent `agent` (`agentTurnSpan`)
 * received in the window `[from, to)` of the slice. The window narrows first, on index I1.
 */
export async function requireAgent(
  tx: Tx,
  chain: LedgerContext,
  agent: string,
  window: Pick<MetricsQuery, "from" | "to">,
): Promise<void> {
  const found = await dbOf(tx).execute(
    sql`select 1 from span s where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId} and s.environment_id = ${chain.environmentId} and ${atOrAfterFloor("s", chain)} and s.received_at >= ${window.from}::timestamptz and s.received_at < ${window.to}::timestamptz and ${agentTurnSpan("s", agent)} limit 1`,
  );
  if (found.length === 0) {
    throw notFound("Agent not found");
  }
}

/** The queryable transaction of a handle, or the raw `TenantTx` that code outside the layers still passes. */
export function queryable(tx: Tx | TenantTx): TenantTx {
  return tx instanceof Tx ? dbOf(tx) : tx;
}

/** `(a, b, c)` of bound values, for an `in` list. */
export function inList(values: readonly (string | number)[]): SQL {
  return sql`(${sql.join(
    values.map((v) => sql`${v}`),
    sql`, `,
  )})`;
}

/** Order of two texts by code unit. */
export function compareText(x: string, y: string): number {
  if (x === y) return 0;
  return x < y ? -1 : 1;
}
