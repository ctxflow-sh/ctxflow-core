-- name: DeliveredWindow :many
-- The items delivered in the window by the turns that need no rule: the distinct items of the tool and retrieval spans,
-- once per turn, with the document that any row of the turn declares for them. A trace with a selection step, or with an
-- item known only by the hash of its text, is left to rules_delivery.go.
-- Totals (part 'totals': every turn of the window, the chunks and turns per bucket of the counted ones), the figures of
-- every document (part 'doc'), for the caller to add the rest before it takes the top ones, and the turns left to the
-- rule with their calls (part 'turn').
with recursive 
act as materialized (
  select distinct on (s.trace_id, s.span_id)
     s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
     s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref,
     s.agent_name, s.agent_key, s.service_name, s.ended_at, s.tool_side, s.tool_remote,
     s.pair_id, s.status, s.tool_status, s.seq
  from span s
  where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    and s.received_at >= @range_from::timestamptz and s.received_at < @range_to::timestamptz
    and (s.turn_kind = 'agent' or s.llm_operation is not null or s.tool_name is not null or s.tool_kind is not null)
  order by s.trace_id, s.span_id, s.seq desc),
sub_up(trace_id, span_id, next, state, depth) as (
  select a.trace_id, a.span_id, a.parent_span_id, 0, 0
  from act a where a.turn_kind = 'agent' and a.parent_span_id is not null
  union all
  select u.trace_id, u.span_id, p.parent_span_id,
         case when p.turn_kind = 'agent' or p.tool_kind is not null then 1
              when p.step_name is not null then 2 else 0 end,
         u.depth + 1
  from sub_up u cross join lateral (
    select p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    from span p
    where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id AND p.received_at >= @received_floor
      and p.trace_id = u.trace_id and p.span_id = u.next
    order by p.seq desc nulls last limit 1) p
  where u.state = 0 and u.next is not null and u.depth < 32),
sub_roots as (select distinct trace_id, span_id from sub_up where state = 1),
agent_turn as (
  select a.trace_id, a.span_id as turn_span, a.started_at, coalesce(a.agent_name, a.agent_key) as agent,
         false as trace_turn, a.span_id as ref_span, a.agent_name, a.service_name as agent_service
  from act a
  left join act p on p.trace_id = a.trace_id and p.span_id = a.parent_span_id
                 and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null)
  where a.turn_kind = 'agent' and p.span_id is null and not exists (select 1 from sub_roots r where r.trace_id = a.trace_id and r.span_id = a.span_id)),
turns as materialized (
  select * from agent_turn
  union all
  select a.trace_id, null::text, min(a.started_at), null::text, true,
         (array_agg(a.span_id order by (a.parent_span_id is not null), a.started_at nulls last, a.span_id))[1],
         null::text, null::text
  from act a group by a.trace_id
  having not exists (select 1 from agent_turn t where t.trace_id = a.trace_id)),
retrieved_documents as materialized (
  select span.trace_id, span.span_id, span.parent_span_id, span.seq, span.started_at, span.ended_at, span.tool_kind,
    d.item_ref, d.kind, d.text_hash, d.dropped, d.rank,
    nullif(d.declared ->> 'ctxflow.source_id', '') as source_id,
    nullif(d.declared ->> 'ctxflow.source_title', '') as title
  from span
  join span_document d on d.span_id = span.id and d.item_ref not like 'unverifiable:%'
  where span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @received_floor
          and span.received_at >= @range_from::timestamptz and span.received_at < @range_to::timestamptz and (span.tool_name is not null or span.tool_kind is not null)
    and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = span.trace_id AND l.span_id = span.span_id AND l.seq > span.seq)),

ruled as materialized (
  select s.trace_id
  from span s
  where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    and s.received_at >= @range_from::timestamptz and s.received_at < @range_to::timestamptz and s.tool_kind in ('rerank', 'select')
  union
  select r.trace_id from retrieved_documents r where r.item_ref = 'hash:' || r.text_hash),
sm as materialized (
  select distinct on (a.trace_id, a.span_id) a.trace_id, a.span_id, a.id, a.seq, t.turn_span
  from act a join turns t on t.trace_id = a.trace_id
  where a.tool_name is not null or a.tool_kind is not null
  order by a.trace_id, a.span_id,
    (t.turn_span is not null and t.started_at <= a.started_at) desc, t.started_at desc nulls last),
d as materialized (
  select distinct on (r.trace_id, sm.turn_span, r.kind, r.item_ref)
    r.trace_id, sm.turn_span, r.item_ref, r.kind, r.source_id, r.title
  from retrieved_documents r
  join sm on sm.trace_id = r.trace_id and sm.span_id = r.span_id
  where r.trace_id not in (select x.trace_id from ruled x)
  order by r.trace_id, sm.turn_span, r.kind, r.item_ref, (r.source_id is null), (r.title is null), r.started_at desc nulls last, r.source_id),
per_turn as (select count(*)::int as n from d group by trace_id, turn_span),
-- The turns left to the rule, each with the row ids of its calls. A call sent again after the window is left out.
ruled_turns as (
  select coalesce(sm.turn_span, '') as turn_span, array_agg(sm.id) as calls
  from sm
  where sm.trace_id in (select x.trace_id from ruled x)
    and not exists (select 1 from span l where l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id
      AND l.received_at >= @received_floor AND l.trace_id = sm.trace_id AND l.span_id = sm.span_id AND l.seq > sm.seq)
  group by sm.trace_id, sm.turn_span),
totals as (
  select (select count(*) from turns)::int as turns, coalesce(sum(n), 0)::int as chunks,
    array[0, (count(*) filter (where n = 1))::int, (count(*) filter (where n between 2 and 3))::int,
      (count(*) filter (where n between 4 and 6))::int, (count(*) filter (where n >= 7))::int] as buckets
  from per_turn),
docs as (
  select source_id, (array_agg(title) filter (where title is not null))[1] as title,
    count(*)::int as delivered, count(distinct (trace_id, turn_span))::int as turns
  from d where source_id is not null and kind = 'chunk'
  group by source_id
  order by delivered desc, source_id)
select 'totals'::text as part, to_jsonb(totals) as body from totals
union all
select 'doc', to_jsonb(docs) from docs
union all
select 'turn', to_jsonb(ruled_turns) from ruled_turns;

-- name: DeliveredCalls :many
-- These calls (span row ids): what rules_delivery.go reads of each.
SELECT id, trace_id, span_id, parent_span_id, seq, started_at, ended_at, tool_kind, tool_status, status, selection_received
FROM span
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND received_at >= @received_floor
  AND id = ANY(@span_ids::bigint[]);

-- name: DeliveredItems :many
-- Every item row of these spans (span row ids), the left-out ones included, with the document each declares. One index
-- probe per span: with all the ids in one condition the planner can scan every item of the environment.
SELECT d.span_id, d.rank, d.item_ref, d.kind, d.text_hash, d.dropped,
  coalesce(d.declared ->> 'ctxflow.source_id', '')::text AS source_id,
  coalesce(d.declared ->> 'ctxflow.source_title', '')::text AS title
FROM unnest(@span_ids::bigint[]) AS wanted(id)
CROSS JOIN LATERAL (
  SELECT x.span_id, x.rank, x.item_ref, x.kind, x.text_hash, x.dropped, x.declared
  FROM span_document x
  WHERE x.tenant_id = @tenant_id AND x.project_id = @project_id AND x.environment_id = @environment_id AND x.span_id = wanted.id
  ORDER BY x.rank) d;

-- name: DeliveredParents :many
-- The parent of every span of these traces, latest version last: the chain that says which call contains which.
select trace_id, span_id, parent_span_id
from span
where tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND received_at >= @received_floor
  and trace_id = any(@trace_ids::text[])
order by seq;
