/**
 * The turns and tool calls of a window, in SQL, for the reads that aggregate over many turns (counts,
 * ratios, the list of omissions). They follow the shape measured for "turns per day": narrow first
 * to the activity spans of the window (index I1), then the latest version of each span, then the
 * turns.
 *
 * A turn here is the one `labelTrace` finds, with two bounded differences, both only on a window:
 * - step turns (a pipeline step with LLM or tool activity and no agent) are not counted;
 * - a call goes to the agent turn of its trace that started last before it (the one that contains it
 *   when several overlap), not to the one the labels give.
 * - the two sides of a call pair by the shared rule of `call-pairing.repo.ts`.
 * The per-turn pages (turn detail, conversation turns) use `labelTrace` itself.
 */
import { atOrAfterFloor } from "../db/ledger-floor";
import { sql, type SQL } from "drizzle-orm";
import type { MetricsQuery } from "#shared/metrics";
import { activityPredicate } from "../trace/trace.repo";
import { callKeySql, callTwinsSql, isToolRowSql } from "./call-pairing.repo";
import type { LedgerContext } from "../ledger";
import { dbOf, type Tx } from "../utils/tenant";
import { inAgentTurnTraces, subAgentSql } from "./slice.repo";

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
  const window = [
    sql` and s.received_at >= ${query.from}::timestamptz`,
    sql` and s.received_at < ${query.to}::timestamptz`,
  ];
  const agent = query.agent;
  // A slice names its traces: the agent is then filtered on the turn rows, not narrowed again here.
  const candidate =
    agent === undefined || traces !== undefined
      ? sql``
      : sql` and ${inAgentTurnTraces(chain, query, sql.raw("s.trace_id"), agent)}`;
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
    and s.environment_id = ${chain.environmentId} and ${atOrAfterFloor("s", chain)}${sql.join(window)}${candidate}
    and ${activityPredicate}
  order by s.trace_id, s.span_id, s.seq desc`
      : sql`select distinct on (s.trace_id, s.span_id)
         s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
         s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref,
         s.agent_name, s.agent_key, s.service_name, s.ended_at, s.tool_side, s.tool_remote,
         s.pair_id, s.status, s.tool_status
  from span s
  where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
    and s.environment_id = ${chain.environmentId} and ${atOrAfterFloor("s", chain)}${sql.join(window)}${candidate}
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
  where a.turn_kind = 'agent' and p.span_id is null and not ${subAgentSql("a", sql`${chain.tenantId}`, sql`${chain.projectId}`, sql`${chain.environmentId}`)}),
turns as materialized (
  select * from agent_turn
  union all
  select a.trace_id, null::text, min(a.started_at), null::text, true,
         (array_agg(a.span_id order by (a.parent_span_id is not null), a.started_at nulls last, a.span_id))[1],
         null::text, null::text
  from act a group by a.trace_id
  having not exists (select 1 from agent_turn t where t.trace_id = a.trace_id)),
calls0 as (
  select distinct on (a.id) a.id, a.trace_id, a.span_id, a.parent_span_id, a.started_at, a.ended_at as ended_at,
         coalesce(a.tool_kind, 'tool') as kind, coalesce(a.tool_name, 'unknown') as name,
         coalesce(a.tool_side, 'client') as side, coalesce(a.tool_remote, false) as remote, a.pair_id,
         coalesce(a.tool_status, a.status) as status, t.turn_span, t.agent,
         ${isToolRowSql(sql`coalesce(a.tool_kind, 'tool')`, sql`a.tool_name`)} as is_tool
  from act a join turns t on t.trace_id = a.trace_id
  where a.tool_name is not null or a.tool_kind is not null
  order by a.id, (t.turn_span is not null and t.started_at <= a.started_at) desc, t.started_at desc nulls last),
${callTwinsSql("pair_twin", "calls0", { parentSpanId: "parent_span_id", name: "name", side: "side", pairId: "pair_id", startedAt: "started_at", endedAt: "ended_at" })},
calls2 as (
  select c.*,
         ${callKeySql("c", "w", "'call:'")} as lkey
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

/** Readers inside `withoutNestedLoops` per transaction. */
const nestedLoopsOff = new WeakMap<Tx, number>();
/** The `jit` setting each transaction had before its first `withoutNestedLoops`. */
const jitBefore = new WeakMap<Tx, string>();

/**
 * Runs a WINDOW AGGREGATE over `windowTurnCtes` with nested loops off, then restores the setting.
 * With an agent filter the planner estimates about one row for `act` (the semi join on the agent's
 * turn spans), picks a nested loop that rescans the CTE per row, and a one-month read at 1M spans
 * does not finish. An aggregate reads many rows on purpose and has no use for a nested loop.
 * Use it for counts, sums and summaries over a whole window, and for a statement whose inputs are
 * already bounded in materialized CTEs (the slice statement of the omissions list). Do not use it when
 * the statement relies on a per-row index probe over `span` (an ordered index scan with a limit): it
 * needs the nested loop.
 */
export async function withoutNestedLoops<T>(
  tx: Tx,
  read: () => Promise<T>,
): Promise<T> {
  // `set local` ends with the transaction, and the setting is put back on after a good read; a
  // failed read leaves the transaction aborted, so no reset runs and the original error is kept.
  // Readers that run together on one transaction share the setting: it goes off with the first and
  // back on after the last, so none of them puts it back on under another one that still needs it.
  const running = (nestedLoopsOff.get(tx) ?? 0) + 1;
  nestedLoopsOff.set(tx, running);
  if (running === 1) {
    await dbOf(tx).execute(sql`set local enable_nestloop = off`);
    // The planner prices a forbidden nested loop (the sub-agent walk probes by index) at a huge
    // cost, which would make it compile the statement with the JIT for seconds.
    const [row] = await dbOf(tx).execute(
      sql`select current_setting('jit') as jit`,
    );
    jitBefore.set(tx, String(row?.jit ?? "on"));
    await dbOf(tx).execute(sql`set local jit = off`);
  }
  let out: T;
  try {
    out = await read();
  } finally {
    nestedLoopsOff.set(tx, (nestedLoopsOff.get(tx) ?? 1) - 1);
  }
  const left = nestedLoopsOff.get(tx) ?? 0;
  if (left === 0) {
    await dbOf(tx).execute(sql`set local enable_nestloop = on`);
    await dbOf(tx).execute(
      sql`select set_config('jit', ${jitBefore.get(tx) ?? "on"}, true)`,
    );
  }
  return out;
}
