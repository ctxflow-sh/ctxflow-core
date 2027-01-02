-- Queries of the data reads: the spans received and their ingest lag, and the steps of the pipeline runs. Each one
-- pins the chain key and narrows by the time received before it computes anything.

-- name: IngestLagFigures :many
-- Spans received per UTC day and over the window (`is_total`), re-sent ones included, with the lag from the end of a
-- span to its reception. A span with no end (`no_end`), or one that ends after it was received (`ends_late`, a clock
-- ahead), has no lag. With `bucket_seconds` above 0 the spans are per bucket of that many seconds instead of per day,
-- and `day` is the start of the bucket in epoch seconds.
select (grouping(received.day) = 1)::boolean as is_total, coalesce(received.day, '')::text as day,
       count(*)::bigint as spans, count(received.lag_ms)::bigint as measured,
       count(*) filter (where received.no_end)::bigint as no_end, count(*) filter (where received.ends_late)::bigint as ends_late,
       coalesce(min(received.lag_ms), 0)::float8 as min_ms, coalesce(avg(received.lag_ms), 0)::float8 as avg_ms,
       coalesce(max(received.lag_ms), 0)::float8 as max_ms,
       coalesce(percentile_cont(0.95) within group (order by received.lag_ms), 0)::float8 as p95_ms,
       coalesce(percentile_cont(0.99) within group (order by received.lag_ms), 0)::float8 as p99_ms
from (
  select case when @bucket_seconds::bigint > 0
              then (floor(extract(epoch from s.received_at) / @bucket_seconds::bigint) * @bucket_seconds::bigint)::bigint::text
              else to_char(s.received_at at time zone 'UTC', 'YYYY-MM-DD') end as day,
         case when s.ended_at <= s.received_at then extract(epoch from s.received_at - s.ended_at) * 1000 end::float8 as lag_ms,
         s.ended_at is null as no_end, coalesce(s.ended_at > s.received_at, false) as ends_late
  from span s
  where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
    and s.received_at >= @from_at::timestamptz and s.received_at < @to_at::timestamptz) received
group by grouping sets ((), (received.day));

-- name: PipelineStepFigures :many
-- The steps of the runs per pipeline and step name: the distinct runs, the step spans (a retry is one more) and their
-- latency. The runs are the ones RunCountsByDay counts (first start in the window): change the two together. Narrowed
-- to the run spans of the window (span_pipeline_received_idx), then the latest version of each; the first start is one
-- probe of span_pipeline_idx for each run with a step. A span with no step name uses its ingestion phase. A step span with no pipeline name takes the name of its run, the
-- smallest one any of its run spans gives (one probe of span_pipeline_idx for each run that needs it).
with latest as materialized (
  select distinct on (s.trace_id, s.span_id)
         s.pipeline_ref, s.pipeline_name, s.step_name, s.step_kind, s.started_at, s.ended_at
  from span s
  where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
    and s.pipeline_ref is not null
    and s.received_at >= @from_at::timestamptz and s.received_at < @to_at::timestamptz
  order by s.trace_id, s.span_id, s.seq desc),
steps as materialized (
  select u.pipeline_ref, u.pipeline_name, u.step, u.ms
  from (
    select l.pipeline_ref, l.pipeline_name,
           coalesce(l.step_name, case when l.step_kind in ('parse', 'chunk', 'embed', 'upsert', 'delete') then l.step_kind end) as step,
           case when l.ended_at >= l.started_at then extract(epoch from l.ended_at - l.started_at) * 1000 end::float8 as ms
    from latest l) u
  where u.step is not null),
counted as materialized (
  select r.pipeline_ref
  from (select distinct u.pipeline_ref from steps u) r
  cross join lateral (
    select min(s.started_at) as first_at from span s
    where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
      and s.pipeline_ref = r.pipeline_ref and s.received_at >= @floor_at::timestamptz) f
  where f.first_at >= @from_at::timestamptz and f.first_at < @to_at::timestamptz),
-- The name of a run as PipelineRunNames (queries_pipelines.sql) reads it: change the two together.
names as materialized (
  select r.pipeline_ref, n.name
  from (select distinct u.pipeline_ref from steps u join counted c on c.pipeline_ref = u.pipeline_ref
        where u.pipeline_name is null) r
  cross join lateral (
    select min(s.pipeline_name) as name from span s
    where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
      and s.pipeline_ref = r.pipeline_ref and s.received_at >= @floor_at::timestamptz and s.pipeline_name is not null) n)
select coalesce(t.pipeline_name, n.name, '')::text as pipeline,
       (coalesce(t.pipeline_name, n.name) is not null)::boolean as named, t.step::text as step,
       count(distinct t.pipeline_ref)::bigint as runs, count(*)::bigint as executions, count(t.ms)::bigint as measured,
       coalesce(min(t.ms), 0)::float8 as min_ms, coalesce(avg(t.ms), 0)::float8 as avg_ms,
       coalesce(max(t.ms), 0)::float8 as max_ms,
       coalesce(percentile_cont(0.95) within group (order by t.ms), 0)::float8 as p95_ms,
       coalesce(percentile_cont(0.99) within group (order by t.ms), 0)::float8 as p99_ms
from steps t
join counted c on c.pipeline_ref = t.pipeline_ref
left join names n on n.pipeline_ref = t.pipeline_ref
group by 1, 2, 3;
