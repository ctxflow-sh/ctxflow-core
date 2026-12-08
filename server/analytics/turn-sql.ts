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
 * - a server call with no pair id joins the client call of the same trace and name that started last
 *   before it (the tool-calls reader also asks that the client contains it in time; here it is not
 *   checked, so a client that ended earlier still pairs).
 * The per-turn pages (turn detail, conversation turns) use `labelTrace` itself.
 */
import { sql, type SQL } from "drizzle-orm";
import type { MetricsQuery } from "#shared/metrics";
import { RETRIEVAL_SPAN } from "../semconv/generated";
import { activityPredicate } from "../trace/sql";
import type { LedgerContext } from "../ledger";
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
 */
export function windowTurnCtes(
  chain: LedgerContext,
  query: Pick<MetricsQuery, "from" | "to" | "agent">,
): SQL {
  const window: SQL[] = [];
  if (query.from !== undefined)
    window.push(sql` and s.received_at >= ${query.from}::timestamptz`);
  if (query.to !== undefined)
    window.push(sql` and s.received_at < ${query.to}::timestamptz`);
  const agent = query.agent;
  const candidate =
    agent === undefined
      ? sql``
      : sql` and ${inTracesWhere(chain, query, sql.raw("s.trace_id"), (m) => agentTurnSpan(m, agent))}`;
  return sql`
act as materialized (
  select distinct on (s.trace_id, s.span_id)
         s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
         s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref
  from span s
  where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
    and s.environment_id = ${chain.environmentId}${sql.join(window)}${candidate}
    and ${activityPredicate}
  order by s.trace_id, s.span_id, s.seq desc),
agent_turn as (
  select a.trace_id, a.span_id as turn_span, a.started_at, coalesce(x.agent_name, x.agent_key) as agent,
         false as trace_turn, a.span_id as ref_span, x.agent_name, x.service_name as agent_service
  from act a join span x on x.id = a.id
  left join act p on p.trace_id = a.trace_id and p.span_id = a.parent_span_id
                 and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null)
  where a.turn_kind = 'agent' and p.span_id is null),
turns as (
  select * from agent_turn
  union all
  select a.trace_id, null::text, min(a.started_at), null::text, true,
         (array_agg(a.span_id order by (a.parent_span_id is not null), a.started_at nulls last, a.span_id))[1],
         null::text, null::text
  from act a group by a.trace_id
  having not exists (select 1 from agent_turn t where t.trace_id = a.trace_id)),
calls0 as (
  select distinct on (a.id) a.id, a.trace_id, a.span_id, a.started_at, x.ended_at as ended_at,
         coalesce(a.tool_kind, 'tool') as kind, coalesce(a.tool_name, 'unknown') as name,
         coalesce(x.tool_side, 'client') as side, coalesce(x.tool_remote, false) as remote, x.pair_id,
         coalesce(x.tool_status, x.status) as status, t.turn_span, t.agent,
         (coalesce(a.tool_kind, 'tool') = 'tool'
          or (a.tool_kind = 'retrieval' and coalesce(a.tool_name, 'unknown') <> ${RETRIEVAL_SPAN})) as is_tool
  from act a join span x on x.id = a.id join turns t on t.trace_id = a.trace_id
  where a.tool_name is not null or a.tool_kind is not null
  order by a.id, (t.turn_span is not null and t.started_at <= a.started_at) desc, t.started_at desc nulls last),
calls1 as (
  select c.*, count(*) filter (where c.side = 'client')
           over (partition by c.trace_id, c.name order by c.started_at, (c.side = 'client') desc, c.id) as grp
  from calls0 c),
calls2 as (
  select c.*,
         case when c.pair_id is not null then 'pair:' || c.pair_id
              when c.side = 'server' then 'call:' || coalesce(
                min(c.span_id) filter (where c.side = 'client') over (partition by c.trace_id, c.name, c.grp), c.span_id)
              else 'call:' || c.span_id end as lkey
  from calls1 c),
calls as (
  select c.*, bool_or(c.side = 'server') over (partition by c.trace_id, c.turn_span, c.lkey) as has_server_twin
  from calls2 c),
trace_facts as (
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
