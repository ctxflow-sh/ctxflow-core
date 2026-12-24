-- Queries of the load reader: the model calls of the window. A model call is a span with a model operation; one with a
-- direct child that is also a model span and reports tokens is a wrapper of that call and is not counted (the rule of
-- the turn view). The read sees only the window, which sets two limits: a wrapper is recognized only by children
-- received in the window, and the latest version of a span is chosen among its versions that carry a model operation.

-- name: ModelCallFigures :many
-- Calls, latency and tokens over the whole window, per UTC day, per provider and model, and per provider, model and
-- day (`by_model`, `by_day`). Narrowed to the model spans of the window, then the latest version of each. The day is
-- the one the call starts, or with no start the one it was received; a day outside [bucket_from, bucket_last] is ''.
with latest as materialized (
  select distinct on (s.trace_id, s.span_id)
         s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.ended_at, s.received_at,
         s.llm_provider, s.llm_model, s.llm_tokens_in, s.llm_tokens_out
  from span s
  where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
    and s.received_at >= @from_at::timestamptz and s.received_at < @to_at::timestamptz
    and s.llm_operation is not null
  order by s.trace_id, s.span_id, s.seq desc),
wrappers as (
  select distinct c.trace_id, c.parent_span_id as span_id from latest c
  where c.parent_span_id is not null and (c.llm_tokens_in is not null or c.llm_tokens_out is not null)),
calls as (
  select case when coalesce(l.started_at, l.received_at) between @bucket_from::timestamptz and @bucket_last::timestamptz
              then to_char(coalesce(l.started_at, l.received_at) at time zone 'UTC', 'YYYY-MM-DD') end as day,
         l.llm_provider, l.llm_model, l.llm_tokens_in, l.llm_tokens_out,
         case when l.ended_at >= l.started_at then extract(epoch from l.ended_at - l.started_at) * 1000 end::float8 as ms
  from latest l
  left join wrappers w on w.trace_id = l.trace_id and w.span_id = l.span_id
  where w.span_id is null)
select (grouping(c.llm_model) = 0)::boolean as by_model, (grouping(c.day) = 0)::boolean as by_day,
       coalesce(c.day, '')::text as day, c.llm_provider as provider, c.llm_model as model,
       count(*)::bigint as calls, count(c.ms)::bigint as measured,
       coalesce(min(c.ms), 0)::float8 as min_ms, coalesce(avg(c.ms), 0)::float8 as avg_ms,
       coalesce(max(c.ms), 0)::float8 as max_ms,
       coalesce(percentile_cont(0.95) within group (order by c.ms), 0)::float8 as p95_ms,
       coalesce(percentile_cont(0.99) within group (order by c.ms), 0)::float8 as p99_ms,
       count(*) filter (where c.llm_tokens_in is not null or c.llm_tokens_out is not null)::bigint as with_tokens,
       count(c.llm_tokens_in)::bigint as with_tokens_in, coalesce(sum(c.llm_tokens_in), 0)::bigint as tokens_in,
       count(c.llm_tokens_out)::bigint as with_tokens_out, coalesce(sum(c.llm_tokens_out), 0)::bigint as tokens_out
from calls c
group by grouping sets ((), (c.day), (c.llm_provider, c.llm_model), (c.llm_provider, c.llm_model, c.day));
