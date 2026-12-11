/**
 * The turns and tool calls of a window, in SQL, for the reads that aggregate over many turns (counts,
 * ratios, the list of omissions). They follow the shape measured for "turns per day": narrow first
 * to the activity spans of the window (index I1), then the latest version of each span, then the
 * turns.
 *
 * A turn here is the one `labelTrace` finds, with two bounded differences, both only on a window:
 * - step turns (rule P1: a pipeline step with LLM or tool activity and no agent) are not counted;
 * - a call goes to the agent turn of its trace that started last before it (the one that contains it
 *   when several overlap), not to the one the labels give.
 * - the two sides of a call pair by the shared rule of `call-pairing.ts`.
 * The per-turn pages (turn detail, conversation turns) use `labelTrace` itself.
 */
import { sql, type SQL } from "drizzle-orm";
import type { MetricsQuery } from "#shared/metrics";
import { activityPredicate } from "../trace/sql";
import { callTwinsSql, isToolRowSql } from "./call-pairing";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { agentTurnSpan, inTracesWhere } from "./slice";

/**
 * The CTEs `act`, `turns`, `calls` and `tstat` of the window and agent of `query`, to follow a
 * `with` (they carry no leading keyword and no trailing comma).
 * - `act`: latest versions of the activity spans received in the window;
 * - `turns`: (trace_id, turn_span, started_at, agent, trace_turn) one per agent turn span plus one
 *   per trace with activity and no agent turn span;
 * - `calls`: the tool call spans, each with its turn and logical key;
 * - `tstat`: one row per turn with has_retrieval, has_action, has_client, has_unlinked, has_failed,
 *   has_conversation, has_user.
 * The agent filter is `agent = $agent` on `turns`/`tstat`/`calls`: see {@link agentFilter}.
 * `traces` narrows `act` to those traces (a page or a slice of a list reads only its own traces).
 */
export function windowTurnCtes(
  chain: LedgerContext,
  query: Pick<MetricsQuery, "from" | "to" | "agent">,
  traces?: readonly string[],
): SQL {
  const window: SQL[] = [];
  if (query.from !== undefined)
    window.push(sql` and s.received_at >= ${query.from}::timestamptz`);
  if (query.to !== undefined)
    window.push(sql` and s.received_at < ${query.to}::timestamptz`);
  const agent = query.agent;
  // A slice names its traces: the agent is then filtered on the turn rows, not narrowed again here.
  const candidate =
    agent === undefined || traces !== undefined
      ? sql``
      : sql` and ${inTracesWhere(chain, query, sql.raw("s.trace_id"), (m) => agentTurnSpan(m, agent))}`;
  // Only these traces (one slice of a list).
  const act =
    traces === undefined
      ? sql`select distinct on (s.trace_id, s.span_id)
         s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
         s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref,
         s.agent_name, s.agent_key, s.service_name, s.ended_at, s.tool_side, s.tool_remote,
         s.pair_id, s.status, s.tool_status
  from span s
  where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
    and s.environment_id = ${chain.environmentId}${sql.join(window)}${candidate}
    and ${activityPredicate}
  order by s.trace_id, s.span_id, s.seq desc`
      : sql`select distinct on (s.trace_id, s.span_id)
         s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
         s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref,
         s.agent_name, s.agent_key, s.service_name, s.ended_at, s.tool_side, s.tool_remote,
         s.pair_id, s.status, s.tool_status
  from span s
  where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
    and s.environment_id = ${chain.environmentId}${sql.join(window)}${candidate}
    and s.trace_id = any(array(select jsonb_array_elements_text(${JSON.stringify(traces)}::jsonb)))
    and ${activityPredicate}
  order by s.trace_id, s.span_id, s.seq desc`;
  return sql`
act as materialized (
  ${act}),
agent_turn as (
  select a.trace_id, a.span_id as turn_span, a.started_at, coalesce(a.agent_name, a.agent_key) as agent,
         false as trace_turn, a.span_id as ref_span, a.agent_name, a.service_name as agent_service
  from act a
  left join act p on p.trace_id = a.trace_id and p.span_id = a.parent_span_id
                 and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null)
  where a.turn_kind = 'agent' and p.span_id is null),
turns as materialized (
  select * from agent_turn
  union all
  select a.trace_id, null::text, min(a.started_at), null::text, true,
         (array_agg(a.span_id order by (a.parent_span_id is not null), a.started_at nulls last, a.span_id))[1],
         null::text, null::text
  from act a group by a.trace_id
  having not exists (select 1 from agent_turn t where t.trace_id = a.trace_id)),
calls0 as (
  select distinct on (a.id) a.id, a.trace_id, a.span_id, a.started_at, a.ended_at as ended_at,
         coalesce(a.tool_kind, 'tool') as kind, coalesce(a.tool_name, 'unknown') as name,
         coalesce(a.tool_side, 'client') as side, coalesce(a.tool_remote, false) as remote, a.pair_id,
         coalesce(a.tool_status, a.status) as status, t.turn_span, t.agent,
         ${isToolRowSql(sql`coalesce(a.tool_kind, 'tool')`, sql`a.tool_name`)} as is_tool
  from act a join turns t on t.trace_id = a.trace_id
  where a.tool_name is not null or a.tool_kind is not null
  order by a.id, ${callTurnOrder("a", "t")}),
${callTwinsSql("pair_twin", "calls0", { name: "name", side: "side", pairId: "pair_id", startedAt: "started_at", endedAt: "ended_at" })},
calls2 as (
  select c.*,
         case when c.pair_id is not null then 'pair:' || c.pair_id
              else 'call:' || coalesce(w.client_span_id, c.span_id) end as lkey
  from calls0 c left join pair_twin w on w.trace_id = c.trace_id and w.span_id = c.span_id),
calls as materialized (
  select c.*, bool_or(c.side = 'server') over (partition by c.trace_id, c.turn_span, c.lkey) as has_server_twin
  from calls2 c),
trace_facts as materialized (
  select a.trace_id, min(a.conversation_key) as conv, bool_or(a.end_user_ref is not null) as has_user
  from act a group by a.trace_id),
tstat as (
  select t.trace_id, t.turn_span, t.started_at, t.agent, t.trace_turn, t.ref_span, t.agent_name, t.agent_service,
         coalesce(bool_or(c.kind = 'retrieval'), false) as has_retrieval,
         coalesce(bool_or(c.is_tool), false) as has_action,
         coalesce(bool_or(c.side = 'client'), false) as has_client,
         coalesce(bool_or(c.side = 'client' and c.remote and not c.has_server_twin), false) as has_unlinked,
         coalesce(bool_or(c.status = 'error'), false) as has_failed,
         f.conv, f.conv is not null as has_conversation, f.has_user
  from turns t
  left join calls c on c.trace_id = t.trace_id and c.turn_span is not distinct from t.turn_span
  join trace_facts f on f.trace_id = t.trace_id
  group by t.trace_id, t.turn_span, t.started_at, t.agent, t.trace_turn, t.ref_span, t.agent_name,
           t.agent_service, f.conv, f.has_user)`;
}

/**
 * THE order that puts a call in a turn (the agent turn that started last before it, else the
 * latest): `distinct on (<call key>)` over the call joined to its turns. `call` and `turn` are
 * aliases of the caller; `turn` has `turn_span` and `started_at`.
 */
export function callTurnOrder(call: string, turn: string): SQL {
  const c = sql.raw(call);
  const t = sql.raw(turn);
  return sql`(${t}.turn_span is not null and ${t}.started_at <= ${c}.started_at) desc, ${t}.started_at desc nulls last`;
}

/**
 * The CTEs `turn_spans` and `turned` that put each row of the CTE `rows` in its turn, for the reads
 * that start from the call rows of a narrowed slice. The agent turns are the agent spans
 * (`agentTurnSpan`, latest version) received in `scope`, read through the activity index like `act`
 * of `windowTurnCtes`; the call goes to one of them by {@link callTurnOrder}. `turn_span` is null
 * when the trace has no agent turn in `scope` (the trace is then one turn). `scope` is a predicate
 * over the alias `s` that pins tenant, project, environment(s) and the window. `rows` has the
 * columns `tenant_id`, `project_id`, `environment_id`, `trace_id`, `started_at` and the unique
 * `key`. `rows` and `key` are constants of the caller. `turned` is `rows` plus `turn_span`.
 */
export function turnOfRowsCtes(rows: string, key: string, scope: SQL): SQL {
  const r = sql.raw(rows);
  const k = sql.raw(key);
  return sql`turn_spans as materialized (
  select t.tenant_id, t.project_id, t.environment_id, t.trace_id, t.span_id as turn_span, t.started_at
  from (
    select distinct on (s.trace_id, s.span_id) s.*
    from span s where ${scope} and ${activityPredicate} and s.turn_kind = 'agent'
    order by s.trace_id, s.span_id, s.seq desc) t
  where ${agentTurnSpan("t")}),
turned as materialized (
  select distinct on (r.${k}) r.*, w.turn_span
  from ${r} r left join turn_spans w
    on w.tenant_id = r.tenant_id and w.project_id = r.project_id
   and w.environment_id = r.environment_id and w.trace_id = r.trace_id
  order by r.${k}, ${callTurnOrder("r", "w")})`;
}

/** `and <alias>.agent = $agent` when the slice has an agent; else nothing. `alias` is a constant of the caller. */
export function agentFilter(
  alias: string,
  query: Pick<MetricsQuery, "agent">,
): SQL {
  return query.agent === undefined
    ? sql``
    : sql` and ${sql.raw(alias)}.agent = ${query.agent}`;
}

/**
 * `tstat` rows that are a `no_retrieval` omission (before the confidence): no retrieval call, no
 * remote client call without a server twin, a synthesized turn only with a client call, and an agent
 * that retrieves at all (in the window).
 */
export const NO_RETRIEVAL_ROW = sql`(not t.has_retrieval and not t.has_unlinked
  and (not t.trace_turn or t.has_client)
  and (t.agent is null or t.agent in (select r.agent from tstat r where r.has_retrieval and r.agent is not null)))`;

/**
 * The pre-filter of {@link NO_RETRIEVAL_ROW} for a read of one slice of traces: it leaves out the
 * "agent retrieves at all" clause, which is a fact of the whole window that a slice cannot see. It
 * lists a superset; the labelled turn decides.
 */
export const NO_RETRIEVAL_CANDIDATE = sql`(not t.has_retrieval and not t.has_unlinked
  and (not t.trace_turn or t.has_client))`;

/**
 * Runs a WINDOW AGGREGATE over `windowTurnCtes` with nested loops off, then restores the setting.
 * With an agent filter the planner estimates about one row for `act` (the semi join on the agent's
 * turn spans), picks a nested loop that rescans the CTE per row, and a one-month read at 1M spans
 * does not finish. An aggregate reads many rows on purpose and has no use for a nested loop.
 * Only for counts, sums and summaries over a whole window: never for a page or a keyset read, which
 * is an ordered index scan with a limit and needs the nested loop.
 */
export async function withoutNestedLoops<T>(
  tx: TenantTx,
  read: () => Promise<T>,
): Promise<T> {
  // `set local` ends with the transaction, and the setting is put back on after a good read; a
  // failed read leaves the transaction aborted, so no reset runs and the original error is kept.
  await tx.execute(sql`set local enable_nestloop = off`);
  const out = await read();
  await tx.execute(sql`set local enable_nestloop = on`);
  return out;
}
