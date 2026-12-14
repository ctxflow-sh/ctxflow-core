import { notFound } from "../errors";
import { eq, gte, lt, sql, type SQL } from "drizzle-orm";
import type { PgColumn } from "drizzle-orm/pg-core";
import type { AgentRef } from "#shared/agent-read";
import type { MetricsQuery } from "#shared/metrics";
import { span } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { dbOf, Tx, type TenantTx } from "../utils/tenant";

/** Filters that pin a table with the chain-key columns to the environment `chain`. */
export function inChain(
  table: {
    tenantId: PgColumn;
    projectId: PgColumn;
    environmentId: PgColumn;
  },
  chain: LedgerContext,
): SQL[] {
  return [
    eq(table.tenantId, chain.tenantId),
    eq(table.projectId, chain.projectId),
    eq(table.environmentId, chain.environmentId),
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
 * The agent span `outer` contains the span `inner` in time (both aliases of `span` rows, `outer` an agent): a
 * different span whose interval holds the other's; of two equal intervals the lower span id contains. Null times
 * contain nothing.
 */
export function agentContainsSql(outer: string, inner: string): SQL {
  const o = (c: string) => col(outer, c);
  const i = (c: string) => col(inner, c);
  return sql`(${o("span_id")} <> ${i("span_id")} and ${o("started_at")} <= ${i("started_at")} and ${o("ended_at")} >= ${i("ended_at")}
    and (${o("started_at")} < ${i("started_at")} or ${o("ended_at")} > ${i("ended_at")} or ${o("span_id")} < ${i("span_id")}))`;
}

/**
 * The direct parent of the span of the alias `inner` is a pipeline step span: an agent that starts a step is a
 * turn of the step even when another agent contains the step in time.
 */
export function stepParentSql(
  inner: string,
  tenant: SQL,
  project: SQL,
  environment: SQL,
): SQL {
  const i = (c: string) => col(inner, c);
  return sql`exists (select 1 from span sp where sp.tenant_id = ${tenant} and sp.project_id = ${project} and sp.environment_id = ${environment} and sp.trace_id = ${i("trace_id")} and sp.span_id = ${i("parent_span_id")} and sp.step_kind is not null)`;
}

/**
 * THE definition of "turn span of an agent", for every SQL read: an agent span (`turn_kind =
 * 'agent'`, the first term of index I1, `span_activity_received_idx`) whose direct parent is not an
 * agent or a tool span (the one-hop sub-agent rule of `labelTrace`: that one is a sub-agent) and that no other agent
 * span of its trace contains in time (the containment rule of `labelTrace`: the lower span id contains an equal interval).
 * With `agent`, only the agent with that id (`agentIdSql`). `alias` is the alias of the `span` row it tests.
 */
export function agentTurnSpan(alias: string, agent?: string): SQL {
  const a = (c: string) => col(alias, c);
  const parent = sql`not exists (select 1 from span p where p.tenant_id = ${a("tenant_id")} and p.project_id = ${a("project_id")} and p.environment_id = ${a("environment_id")} and p.trace_id = ${a("trace_id")} and p.span_id = ${a("parent_span_id")} and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null))`;
  const container = sql`not exists (select 1 from span c where c.tenant_id = ${a("tenant_id")} and c.project_id = ${a("project_id")} and c.environment_id = ${a("environment_id")} and c.trace_id = ${a("trace_id")} and c.turn_kind = 'agent' and ${agentContainsSql("c", alias)} and not ${stepParentSql(alias, a("tenant_id"), a("project_id"), a("environment_id"))})`;
  return agent === undefined
    ? sql`(${a("turn_kind")} = 'agent' and ${parent} and ${container})`
    : sql`(${a("turn_kind")} = 'agent' and ${agentIdSql(alias)} = ${agent} and ${parent} and ${container})`;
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
 * set) that `matches` (it gets the alias `m` of the row). Chain and window narrow first, on the
 * window index.
 */
export function traceIdsWhere(
  chain: LedgerContext,
  query: Partial<Pick<MetricsQuery, "from" | "to">>,
  matches: (alias: string) => SQL,
): SQL {
  const window: SQL[] = [];
  if (query.from !== undefined)
    window.push(sql` and m.received_at >= ${query.from}::timestamptz`);
  if (query.to !== undefined)
    window.push(sql` and m.received_at < ${query.to}::timestamptz`);
  return sql`select m.trace_id from span m where m.tenant_id = ${chain.tenantId} and m.project_id = ${chain.projectId} and m.environment_id = ${chain.environmentId}${sql.join(window)} and ${matches("m")}`;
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
    filters.push(
      inTracesWhere(chain, query, traceId, (m) => agentTurnSpan(m, agent)),
    );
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
    sql`select 1 from span s where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId} and s.environment_id = ${chain.environmentId} and s.received_at >= ${window.from}::timestamptz and s.received_at < ${window.to}::timestamptz and ${agentTurnSpan("s", agent)} limit 1`,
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
