-- name: DeliveredWindow :many
-- What the delivered figure of a window needs, in one read of its calls and their item rows. The turns that need no rule
-- are counted here: the distinct items once per turn, with the document that any row of the turn declares for them
-- (part 'totals': every turn of the window, and the chunks and turns per bucket of the counted ones; part 'doc': the
-- figures of every document, for the caller to add the rest before it takes the top ones). A trace with a selection step,
-- with an item known only by the hash of its text, or with a call that several agent turns contain, is left to
-- rules_delivery.go: its calls come one row per item (part 'call'), those of a turn together, after the parents of the
-- spans between them and their turn (part 'parent'). A trace with overlapping agent turns, or with agent turns and several
-- pipeline steps, comes with all its spans instead (part 'span', latest version last), to be labelled, and with the turns
-- that the totals count for it (part 'turn').
-- The rows are read one at a time (db.Each).
with recursive 
act as materialized (
  select distinct on (s.trace_id, s.span_id)
     s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
     s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref,
     s.agent_name, s.agent_key, s.service_name, s.ended_at, s.tool_side, s.tool_remote,
     s.pair_id, s.status, s.tool_status, s.seq, s.selection_received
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
  select a.trace_id, a.span_id as turn_span, a.started_at, a.ended_at, coalesce(a.agent_name, a.agent_key) as agent,
         false as trace_turn, a.span_id as ref_span, a.agent_name, a.service_name as agent_service
  from act a
  left join act p on p.trace_id = a.trace_id and p.span_id = a.parent_span_id
                 and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null)
  where a.turn_kind = 'agent' and p.span_id is null and not exists (select 1 from sub_roots r where r.trace_id = a.trace_id and r.span_id = a.span_id)),
turns as materialized (
  select * from agent_turn
  union all
  select a.trace_id, null::text, min(a.started_at), null::timestamptz, null::text, true,
         (array_agg(a.span_id order by (a.parent_span_id is not null), a.started_at nulls last, a.span_id))[1],
         null::text, null::text
  from act a group by a.trace_id
  having not exists (select 1 from agent_turn t where t.trace_id = a.trace_id)),
-- A trace with agent turns that two or more pipeline steps split: a step can be a turn of its own, so the rules of the
-- turn view label it whole. A step span has a step kind, and can be received a while after the calls inside it.
stepped as materialized (
  select s.trace_id
  from span s
  where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    and s.received_at >= @steps_from::timestamptz and s.received_at < @steps_to::timestamptz
    and s.step_kind is not null and s.step_name is not null
    and s.trace_id in (select t.trace_id from turns t where not t.trace_turn)
  group by s.trace_id
  having count(distinct s.span_id) > 1),
-- The calls of the window with their turn. A call sent again after the window is left out. They are in the order in which
-- they arrived, so that the probes per call below read their rows where they are stored together.
calls as materialized (
  select c.* from (select x.* from (
    select distinct on (a.trace_id, a.span_id) a.trace_id, a.span_id, a.id, a.seq, a.parent_span_id, a.started_at, a.ended_at,
      a.tool_kind, coalesce(a.tool_status, a.status) is not distinct from 'error' as failed, a.selection_received,
      coalesce(t.turn_span, '') as turn_span,
      -- As the labels of a trace give turns: the only one, else the only one that contains the call in time, else none.
      -- When more than one contains it, the labels choose between them.
      count(*) over w > 1 and count(*) filter (where t.started_at <= a.started_at and t.ended_at >= a.ended_at) over w = 0 as outside,
      count(*) filter (where t.started_at <= a.started_at and t.ended_at >= a.ended_at) over w > 1 as unsure
    from act a join turns t on t.trace_id = a.trace_id
    where a.tool_name is not null or a.tool_kind is not null
    window w as (partition by a.trace_id, a.span_id)
    order by a.trace_id, a.span_id,
      (t.started_at <= a.started_at and t.ended_at >= a.ended_at) desc nulls last) x
  order by x.id offset 0) c
  where (not c.outside or c.trace_id in (select p.trace_id from stepped p)) and not exists (select 1 from span l where l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id
    AND l.received_at >= @received_floor AND l.trace_id = c.trace_id AND l.span_id = c.span_id AND l.seq > c.seq offset 0)),
items as materialized (
  select c.trace_id, c.turn_span, c.span_id, c.started_at, d.rank, d.item_ref, d.kind, d.text_hash, d.dropped,
    nullif(d.declared ->> 'ctxflow.source_id', '') as source_id,
    nullif(d.declared ->> 'ctxflow.source_title', '') as title
  from calls c
  cross join lateral (
    select x.rank, x.item_ref, x.kind, x.text_hash, x.dropped, x.declared
    from span_document x
    where x.tenant_id = @tenant_id AND x.project_id = @project_id AND x.environment_id = @environment_id AND x.span_id = c.id
    offset 0) d),
-- The traces that the rules of the turn view (trace.LabelTrace) label whole: those of the steps above, and those with a
-- call that several turns contain.
relabelled as materialized (
  select c.trace_id from calls c where c.unsure
  union
  select p.trace_id from stepped p),
ruled as materialized (
  select s.trace_id
  from span s
  where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    and s.received_at >= @range_from::timestamptz and s.received_at < @range_to::timestamptz and s.tool_kind in ('rerank', 'select')
  union
  select i.trace_id from items i where i.item_ref = 'hash:' || i.text_hash
  union
  select r.trace_id from relabelled r),
d as materialized (
  select distinct on (i.trace_id, i.turn_span, i.kind, i.item_ref)
    i.trace_id, i.turn_span, i.item_ref, i.kind, i.source_id, i.title
  from items i
  where i.item_ref not like 'unverifiable:%' and i.trace_id not in (select r.trace_id from ruled r)
  order by i.trace_id, i.turn_span, i.kind, i.item_ref, (i.source_id is null), (i.title is null), i.started_at desc nulls last, i.source_id),
per_turn as (select count(*)::int as n from d group by trace_id, turn_span),
totals as (
  select (select count(*) from turns)::int as turns, coalesce(sum(n), 0)::int as chunks,
    array[0, (count(*) filter (where n = 1))::int, (count(*) filter (where n between 2 and 3))::int,
      (count(*) filter (where n between 4 and 6))::int, (count(*) filter (where n >= 7))::int] as buckets
  from per_turn),
docs as (
  select source_id, (array_agg(title) filter (where title is not null))[1] as title,
    count(*)::int as delivered, count(distinct (trace_id, turn_span))::int as turns
  from d where source_id is not null and kind = 'chunk'
  group by source_id),
ruled_calls as materialized (select c.* from calls c where c.trace_id in (select r.trace_id from ruled r)),
-- The calls whose chain the rule can need: another call of the turn did not end more than a millisecond before the call
-- started and, unless the call is a step, did not start more than a millisecond after it ended. For any other pair the
-- rule reads the same with and without the chain (see precedes and explains in rules_delivery.go).
nested as (
  select c.trace_id, c.span_id, c.parent_span_id, c.turn_span, c.seq
  from ruled_calls c
  where c.parent_span_id is not null and c.parent_span_id <> c.turn_span
    and c.trace_id not in (select r.trace_id from relabelled r)
    and exists (select 1 from ruled_calls o
      where o.trace_id = c.trace_id and o.turn_span = c.turn_span and o.span_id <> c.span_id
        and not coalesce(coalesce(o.ended_at, o.started_at) < coalesce(c.started_at, c.ended_at) - interval '1 millisecond', false)
        and (c.tool_kind in ('rerank', 'select')
          or not coalesce(coalesce(c.ended_at, c.started_at) < coalesce(o.started_at, o.ended_at) - interval '1 millisecond', false)))),
-- The spans between those calls and their turn, when they do not hang from the turn or from another of those calls. Each
-- is read once, with its latest parent, up to the turn span.
chain as (
  select h.trace_id, h.span_id, h.turn_span, p.parent_span_id
  from (
    select c.trace_id, c.parent_span_id as span_id, c.turn_span
    from nested c
    left join nested o on o.trace_id = c.trace_id and o.span_id = c.parent_span_id and o.turn_span = c.turn_span
    where o.span_id is null
    group by c.trace_id, c.parent_span_id, c.turn_span
    order by min(c.seq) offset 0) h
  cross join lateral (
    select s.parent_span_id from span s
    where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
      and s.trace_id = h.trace_id and s.span_id = h.span_id
    order by s.seq desc nulls last limit 1) p
  union
  select h.trace_id, h.parent_span_id, h.turn_span, p.parent_span_id
  from chain h
  cross join lateral (
    select s.parent_span_id from span s
    where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
      and s.trace_id = h.trace_id and s.span_id = h.parent_span_id
    order by s.seq desc nulls last limit 1) p
  where h.parent_span_id <> h.turn_span)
select u.part, u.body, u.trace_id, u.turn_span, u.span_id, u.parent_span_id, u.seq, u.started_at, u.ended_at, u.tool_kind,
  u.failed, u.selection_received, u.rank, u.item_ref, u.kind, u.text_hash, u.dropped, u.source_id, u.title,
  u.turn_kind, u.step_name, u.llm_operation, u.in_range
from (
  select 'call'::text as part, null::jsonb as body, c.trace_id, c.turn_span, c.span_id, c.parent_span_id, c.seq, c.started_at,
    c.ended_at, c.tool_kind, c.failed, c.selection_received, i.rank, i.item_ref, i.kind, i.text_hash, i.dropped, i.source_id, i.title,
    null::text as turn_kind, null::text as step_name, null::text as llm_operation, false as in_range
  from ruled_calls c
  left join items i on i.trace_id = c.trace_id and i.span_id = c.span_id
  union all
  select 'parent', null, h.trace_id, '', h.span_id, h.parent_span_id, 0, null, null, null,
    false, null, null, null, null, null, null, null, null, null, null, null, false
  from chain h
  union all
  select 'turn', null, t.trace_id, coalesce(t.turn_span, ''), coalesce(t.turn_span, ''), null, 0, null, null, null,
    false, null, null, null, null, null, null, null, null, null, null, null, false
  from turns t where t.trace_id in (select r.trace_id from relabelled r)
  union all
  select 'span', null, r.trace_id, '', s.span_id, s.parent_span_id, s.seq, s.started_at, s.ended_at, s.tool_kind,
    false, null, null, null, null, null, null, null, null, s.turn_kind, s.step_name, s.llm_operation, s.in_range
  from relabelled r
  cross join lateral (
    select p.span_id, p.parent_span_id, p.seq, p.started_at, p.ended_at, p.tool_kind, p.turn_kind, p.step_name, p.llm_operation,
      p.received_at >= @range_from::timestamptz and p.received_at < @range_to::timestamptz as in_range
    from span p
    where p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id AND p.received_at >= @received_floor
      and p.trace_id = r.trace_id
    offset 0) s
  union all
  select 'totals', to_jsonb(totals), null, '', '', null, 0, null, null, null, false, null, null, null, null, null, null, null, null, null, null, null, false
  from totals
  union all
  select 'doc', to_jsonb(docs), null, '', '', null, 0, null, null, null, false, null, null, null, null, null, null, null, null, null, null, null, false
  from docs) u
order by u.trace_id, (u.part = 'call'), u.turn_span, u.seq, u.span_id, u.rank;
