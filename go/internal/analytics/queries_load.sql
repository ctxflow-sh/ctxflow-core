-- Queries of the load reader: the model calls of the window. A model call is a span with a model operation; one with a
-- model span below it that reports tokens, as a direct child or through plain spans only (no model call, tool, agent or
-- step), is a wrapper of that call and is not counted (the rule of the turn view). Through plain spans the outer call
-- must also be open when the inner one starts. The read sees only the window, which sets two limits: a wrapper is
-- recognized only by the calls received in the window, and the latest version of a span is chosen among its versions
-- that carry a model operation.

-- name: ModelCallFigures :many
-- Calls, latency and tokens over the whole window, per UTC day, per provider and model, and per provider, model and
-- day (`by_model`, `by_day`). Narrowed to the model spans of the window, then the latest version of each. The day is
-- the one the call starts, or with no start the one it was received; a day outside [bucket_from, bucket_last] is ''.
-- With `bucket_seconds` above 0 the calls are per bucket of the time they were received instead of per day, and `day`
-- is the start of the bucket in epoch seconds. With `group_by` ('agent' or 'service', else '') it also returns, per group (`by_group`) and per group and day, the
-- calls and their tokens. The service is the one of the call span. The agent is the one of the turn of the call, taken
-- from `turn_list` (the agent turns received in the window and a margin around it, see TurnsByDay): of the turns of its
-- trace, the newest one that started not after the call, else the newest one. Without `group_by` the extra part is not
-- executed.
with recursive latest as materialized (
  select distinct on (s.trace_id, s.span_id)
         s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.ended_at, s.received_at,
         s.llm_provider, s.llm_model, s.llm_tokens_in, s.llm_tokens_out,
         case when @group_by::text = 'service' then nullif(s.service_name, '') end as service
  from span s
  where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
    and s.received_at >= @from_at::timestamptz and s.received_at < @to_at::timestamptz
    and s.llm_operation is not null
  order by s.trace_id, s.span_id, s.seq desc),
parents as (
  select distinct c.trace_id, c.parent_span_id as span_id from latest c
  where c.parent_span_id is not null and (c.llm_tokens_in is not null or c.llm_tokens_out is not null)),
-- A call can be wrapped through plain spans only when another model span of its trace is open as it starts: one with an
-- earlier start that has not ended, or one with the same start. One pass over each trace in the order of the starts.
starts as (
  select c.trace_id, c.span_id, c.parent_span_id, c.started_at, c.llm_tokens_in, c.llm_tokens_out,
         max(coalesce(c.ended_at, 'infinity'::timestamptz)) over (
           partition by c.trace_id order by c.started_at rows between unbounded preceding and 1 preceding) as open_until,
         count(*) over (partition by c.trace_id, c.started_at) as together
  from latest c),
-- The climb from those calls whose parent is not a model call of the window: each plain span adds its parent.
above(trace_id, span_id, child_started_at, depth) as (
  select c.trace_id, c.parent_span_id, c.started_at, 1 from starts c
  left join latest m on m.trace_id = c.trace_id and m.span_id = c.parent_span_id
  where c.parent_span_id is not null and (c.llm_tokens_in is not null or c.llm_tokens_out is not null)
    and c.started_at is not null and (c.open_until >= c.started_at or c.together > 1) and m.span_id is null
  union
  select u.trace_id, p.parent_span_id, u.child_started_at, u.depth + 1
  from above u cross join lateral (
    select p.parent_span_id, p.llm_operation, p.tool_kind, p.turn_kind, p.step_name
    from span p
    where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id
      and p.received_at >= @floor_at::timestamptz
      and p.trace_id = u.trace_id and p.span_id = u.span_id
    order by p.seq desc nulls last limit 1) p
  where p.llm_operation is null and p.tool_kind is null and p.turn_kind is distinct from 'agent' and p.step_name is null
    and p.parent_span_id is not null and u.depth < 32),
wrappers as (
  select trace_id, span_id from parents
  union
  select a.trace_id, a.span_id from above a
  join latest m on m.trace_id = a.trace_id and m.span_id = a.span_id
  where m.started_at <= a.child_started_at and (m.ended_at is null or m.ended_at >= a.child_started_at)),
calls as (
  select l.trace_id, l.span_id, l.started_at, l.service,
         case when @bucket_seconds::bigint > 0
              then (floor(extract(epoch from l.received_at) / @bucket_seconds::bigint) * @bucket_seconds::bigint)::bigint::text
              when coalesce(l.started_at, l.received_at) between @bucket_from::timestamptz and @bucket_last::timestamptz
              then to_char(coalesce(l.started_at, l.received_at) at time zone 'UTC', 'YYYY-MM-DD') end as day,
         l.llm_provider, l.llm_model, l.llm_tokens_in, l.llm_tokens_out,
         case when l.ended_at >= l.started_at then extract(epoch from l.ended_at - l.started_at) * 1000 end::float8 as ms
  from latest l
  left join wrappers w on w.trace_id = l.trace_id and w.span_id = l.span_id
  where w.span_id is null),
turn_list as (
  select (e.turn ->> 0)::text as trace_id, (e.turn ->> 1)::timestamptz as started_at, (e.turn ->> 2)::text as agent,
         (e.turn ->> 3)::text as agent_name
  from jsonb_array_elements(@turn_list::jsonb) as e(turn)),
picked as (
  select distinct on (c.trace_id, c.span_id) c.trace_id, c.span_id, t.agent, t.agent_name
  from calls c
  join turn_list t on t.trace_id = c.trace_id
  where @group_by::text = 'agent'
  order by c.trace_id, c.span_id, (t.started_at <= c.started_at) desc nulls last, t.started_at desc nulls last,
           t.agent),
grouped as (
  select c.day, c.llm_tokens_in, c.llm_tokens_out,
         case when @group_by::text = 'agent' then p.agent else c.service end as key,
         case when @group_by::text = 'agent' then p.agent_name else c.service end as name
  from calls c
  left join picked p on p.trace_id = c.trace_id and p.span_id = c.span_id
  where @group_by::text <> '')
select (grouping(c.llm_model) = 0)::boolean as by_model, (grouping(c.day) = 0)::boolean as by_day,
       coalesce(c.day, '')::text as day, c.llm_provider as provider, c.llm_model as model,
       count(*)::bigint as calls, count(c.ms)::bigint as measured,
       coalesce(min(c.ms), 0)::float8 as min_ms, coalesce(avg(c.ms), 0)::float8 as avg_ms,
       coalesce(max(c.ms), 0)::float8 as max_ms,
       coalesce(percentile_cont(0.95) within group (order by c.ms), 0)::float8 as p95_ms,
       coalesce(percentile_cont(0.99) within group (order by c.ms), 0)::float8 as p99_ms,
       count(*) filter (where c.llm_tokens_in is not null or c.llm_tokens_out is not null)::bigint as with_tokens,
       count(c.llm_tokens_in)::bigint as with_tokens_in, coalesce(sum(c.llm_tokens_in), 0)::bigint as tokens_in,
       count(c.llm_tokens_out)::bigint as with_tokens_out, coalesce(sum(c.llm_tokens_out), 0)::bigint as tokens_out,
       false as by_group, null::text as group_key, null::text as group_name
from calls c
group by grouping sets ((), (c.day), (c.llm_provider, c.llm_model), (c.llm_provider, c.llm_model, c.day))
union all
select false, (grouping(g.day) = 0)::boolean, coalesce(g.day, '')::text, null::text, null::text,
       count(*)::bigint, 0::bigint, 0::float8, 0::float8, 0::float8, 0::float8, 0::float8,
       count(*) filter (where g.llm_tokens_in is not null or g.llm_tokens_out is not null)::bigint,
       count(g.llm_tokens_in)::bigint, coalesce(sum(g.llm_tokens_in), 0)::bigint,
       count(g.llm_tokens_out)::bigint, coalesce(sum(g.llm_tokens_out), 0)::bigint,
       true, g.key, min(g.name)
from grouped g
group by grouping sets ((g.key), (g.key, g.day));
