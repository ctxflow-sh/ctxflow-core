import { and, eq, gte, lt, sql, type SQL } from "drizzle-orm";
import type { PgColumn } from "drizzle-orm/pg-core";
import type { AgentRef } from "#shared/agent-read";
import type { MetricsQuery } from "#shared/metrics";
import { principal, span, toolCall } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { RETRIEVAL_SPAN } from "../semconv/generated";
import type { TraceTurn } from "../trace/label";
import type { TenantTx } from "../utils/tenant";

/** Filters that pin a table with the chain-key columns to the environment `chain`. */
export function inChain(
  table: Pick<SliceColumns, "tenantId" | "projectId" | "environmentId">,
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
  user?: string | undefined;
};

/** An SQL alias (a constant of the caller, never user text) as a prefix of a column. */
const col = (alias: string, column: string): SQL =>
  sql.raw(`${alias}.${column}`);

/**
 * The id of the agent of a turn span: its `agent_name`, else its `agent_key` (the service that ran
 * it). An agent has no row; this text is its id. It is the same value as `TraceTurn.agent`
 * (`labelTrace`).
 */
export function agentIdSql(alias: string): SQL {
  return sql`coalesce(${col(alias, "agent_name")}, ${col(alias, "agent_key")})`;
}

/**
 * THE definition of "turn span of an agent", for every SQL read: an agent span (`turn_kind =
 * 'agent'`, the first term of index I1, `span_activity_received_idx`) whose direct parent is not an
 * agent or a tool span (rule P3 of `labelTrace`: that one is a sub-agent). With `agent`, only the
 * agent with that id (`agentIdSql`). `alias` is the alias of the `span` row it tests.
 */
export function agentTurnSpan(alias: string, agent?: string): SQL {
  const a = (c: string) => col(alias, c);
  const parent = sql`not exists (select 1 from span p where p.tenant_id = ${a("tenant_id")} and p.project_id = ${a("project_id")} and p.environment_id = ${a("environment_id")} and p.trace_id = ${a("trace_id")} and p.span_id = ${a("parent_span_id")} and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null))`;
  return agent === undefined
    ? sql`(${a("turn_kind")} = 'agent' and ${parent})`
    : sql`(${a("turn_kind")} = 'agent' and ${agentIdSql(alias)} = ${agent} and ${parent})`;
}

/** A span of the alias `alias` that names the end user `user` (`end_user_ref`). */
export function endUserSpan(alias: string, user: string): SQL {
  return sql`${col(alias, "end_user_ref")} = ${user}`;
}

/**
 * Filters of `span` for the chain and the window of `query`: `from` inclusive and `to` exclusive
 * on `received_at`, the time the span arrived (every window index of `span` leads with it).
 */
export function spanWindowFilters(
  chain: LedgerContext,
  query: Pick<MetricsQuery, "from" | "to">,
): SQL[] {
  const filters = inChain(span, chain);
  if (query.from !== undefined)
    filters.push(gte(span.receivedAt, new Date(query.from)));
  if (query.to !== undefined)
    filters.push(lt(span.receivedAt, new Date(query.to)));
  return filters;
}

/**
 * Predicate "the trace of this span has a span matching `matches`". The inner query narrows first
 * (chain and window, on the window index) and the outer one reads only the traces it found.
 * `traceId` is the trace id column of the outer query (qualified when the outer query joins other
 * tables); `matches` gets the alias of the inner `span` row.
 *
 * It finds CANDIDATE traces: a trace with several turns (agents, users) can hold a match for one
 * turn and be read for another. Refine per turn with {@link turnInSlice} on the turns `labelTrace`
 * returns.
 */
export function inTracesWhere(
  chain: LedgerContext,
  query: Pick<MetricsQuery, "from" | "to">,
  traceId: SQL,
  matches: (alias: string) => SQL,
): SQL {
  const window: SQL[] = [];
  if (query.from !== undefined)
    window.push(sql` and m.received_at >= ${query.from}::timestamptz`);
  if (query.to !== undefined)
    window.push(sql` and m.received_at < ${query.to}::timestamptz`);
  return sql`${traceId} in (select m.trace_id from span m where m.tenant_id = ${chain.tenantId} and m.project_id = ${chain.projectId} and m.environment_id = ${chain.environmentId}${sql.join(window)} and ${matches("m")})`;
}

/**
 * Filters of `span` for a slice: the chain key, the window and, when set, the agent and the end
 * user, each as a narrowing to the traces that hold a matching span (`inTracesWhere`).
 *
 * THESE ARE CANDIDATE TRACES, not the turns of the slice. A trace with several turns can match
 * through one and be read for another, and `end_user_ref` can sit on a non-turn span. A reader
 * that returns turns, or counts per turn, must run `labelTrace` on what it reads and keep only the
 * turns for which {@link turnInSlice} is true.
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

/**
 * True when the turn is in the slice: its agent (`TraceTurn.agent`, the agent id) and its end user
 * are the ones asked for. The exact test that follows the candidate narrowing of
 * {@link spanSliceFilters}.
 */
export function turnInSlice(
  turn: Pick<TraceTurn, "agent" | "endUser">,
  query: Pick<SpanSlice, "agent" | "user">,
): boolean {
  return (
    (query.agent === undefined || turn.agent === query.agent) &&
    (query.user === undefined || turn.endUser === query.user)
  );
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
 * Throws 404 unless the environment `chain` has a turn span of the agent `agent` (`agentTurnSpan`)
 * received in the window `[from, to)` of the slice. The window narrows first, on index I1.
 */
export async function requireAgent(
  tx: TenantTx,
  chain: LedgerContext,
  agent: string,
  window: Pick<MetricsQuery, "from" | "to">,
): Promise<void> {
  const bounds: SQL[] = [];
  if (window.from !== undefined)
    bounds.push(sql` and s.received_at >= ${window.from}::timestamptz`);
  if (window.to !== undefined)
    bounds.push(sql` and s.received_at < ${window.to}::timestamptz`);
  const found = await tx.execute(
    sql`select 1 from span s where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId} and s.environment_id = ${chain.environmentId}${sql.join(bounds)} and ${agentTurnSpan("s", agent)} limit 1`,
  );
  if (found.length === 0) {
    throw createError({ statusCode: 404, statusMessage: "Agent not found" });
  }
}

// ---------------------------------------------------------------------------------------------
// Legacy: these read the derived tables (`principal`, `tool_call`) or take a view of them. The
// readers of the turn, conversation and tool tasks still call them; each goes when its last
// caller moves to `span`. New code uses the helpers above.
// ---------------------------------------------------------------------------------------------

/** The columns every analytics view has for slicing: chain key, time of the turn and agent. */
interface SliceColumns {
  tenantId: PgColumn;
  projectId: PgColumn;
  environmentId: PgColumn;
  occurredAt: PgColumn;
  agentId: PgColumn;
}

/**
 * Filters of an environment slice: the chain key, `from` inclusive and `to` exclusive on the event
 * time of the turn, and the agent. They are filters on `turn` once the view is expanded.
 */
export function sliceFilters(
  view: SliceColumns,
  chain: LedgerContext,
  query: Pick<MetricsQuery, "from" | "to" | "agent">,
): SQL[] {
  const filters: SQL[] = [
    eq(view.tenantId, chain.tenantId),
    eq(view.projectId, chain.projectId),
    eq(view.environmentId, chain.environmentId),
  ];
  if (query.from !== undefined)
    filters.push(gte(view.occurredAt, new Date(query.from)));
  if (query.to !== undefined)
    filters.push(lt(view.occurredAt, new Date(query.to)));
  if (query.agent !== undefined) filters.push(eq(view.agentId, query.agent));
  return filters;
}

/** Id of the user `userRef` (the user id as received) in the environment `chain`; null when unknown. */
export async function findPrincipal(
  tx: TenantTx,
  chain: LedgerContext,
  userRef: string,
): Promise<number | null> {
  const [found] = await tx
    .select({ id: principal.id })
    .from(principal)
    .where(
      and(
        eq(principal.tenantId, chain.tenantId),
        eq(principal.projectId, chain.projectId),
        eq(principal.environmentId, chain.environmentId),
        eq(principal.userRef, userRef),
      ),
    );
  return found?.id ?? null;
}

/**
 * Key of a logical tool call inside a turn: `pair:<pair_id>` for the client and server calls of
 * one pair (they count once), `call:<id>` for a call without a pair. The same expression as the
 * `omission` view (migration 0025). Group by `(turn_id, key)`.
 */
export const logicalCallKey = sql<string>`case when ${toolCall.pairId} is null then 'call:' || ${toolCall.id}::text else 'pair:' || ${toolCall.pairId} end`;

/** `RETRIEVAL_SPAN` as an SQL literal (a constant, so a `group by` can repeat the expression). */
export const RETRIEVAL_SPAN_SQL = sql.raw(`'${RETRIEVAL_SPAN}'`);

/**
 * The one definition of a tool call, for every count (Health, Tools, Usage, failed tools): a row of
 * kind `tool`, or of kind `retrieval` with a name of its own (a native or MCP tool that returns
 * items, shown as a tool and also as a retrieval). The generic `retrieval` span of a framework and
 * `rerank` are not tool calls. `RETRIEVAL_SPAN` is the literal `'retrieval'` of the `omission` view
 * and of `metric_m4` (migration 0050) and of the S3 signal (`normalize/signals.ts`).
 *
 * It is judged on the logical call, not on a row: use {@link logicalToolCall} in a `having` over
 * `(turn_id, logicalCallKey)`, so a failing row that is no tool row still fails its call.
 */
export const isToolCall = sql<boolean>`(coalesce(${toolCall.kind}, 'tool') = 'tool' or (${toolCall.kind} = 'retrieval' and ${toolCall.toolName} <> ${RETRIEVAL_SPAN_SQL}))`;

/** `having` of a group by `(turn_id, logicalCallKey)`: the logical call has a tool-call row. */
export const logicalToolCall = sql<boolean>`bool_or(${isToolCall})`;
