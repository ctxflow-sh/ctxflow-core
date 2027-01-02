-- Queries of the health reader: the data side (what the ledger received, the pipeline runs, the artifacts, the chunk
-- writes) and the turn and call counts of the window. Every statement pins the chain key and the retention floor
-- (`floor_at`, or the window start raised to it). The window CTEs are the window turn set of the turn reads.

-- name: IngestReceivedDays :many
-- Spans received per UTC day, and the traces seen in the range by the day of their first span in it (a trace counts
-- once, so the days add up to the total). One pass over the spans of the range.
with pt as materialized (
  select e.trace_id collate "C" as trace_id,
         date_trunc('day', e.received_at at time zone 'UTC') as day, count(*) as n
  from span e
  where e.tenant_id = @tenant_id and e.project_id = @project_id and e.environment_id = @environment_id
    and e.received_at >= @from_at::timestamptz and e.received_at < @to_at::timestamptz
  group by 1, 2)
select 'spans'::text as k, to_char(p.day, 'YYYY-MM-DD')::text as day, sum(p.n)::bigint as n
from pt p group by p.day
union all
select 'traces'::text, to_char(t.first_day, 'YYYY-MM-DD')::text, count(*)::bigint
from (select min(p.day) as first_day from pt p group by p.trace_id) t
group by t.first_day;

-- name: IngestEver :one
-- Whether the environment received any span (inside the retention floor).
select exists (select 1 from span e
               where e.tenant_id = @tenant_id and e.project_id = @project_id and e.environment_id = @environment_id
                 and e.received_at >= @floor_at::timestamptz
               order by e.received_at limit 1)::boolean as found;

-- name: RejectedKeyCount :one
-- The keys whose last rejection is in the window.
select count(*)::int from api_key k
where k.tenant_id = @tenant_id and k.project_id = @project_id and k.environment_id = @environment_id
  and k.last_rejected_at >= @from_at::timestamptz and k.last_rejected_at < @to_at::timestamptz;

-- name: KeyRejections :many
-- The last rejection of each key that has one, newest first. Only the last one is stored.
select k.id, k.name, k.last_rejected_at, k.last_rejection_reason
from api_key k
where k.tenant_id = @tenant_id and k.project_id = @project_id and k.environment_id = @environment_id
  and k.last_rejected_at is not null
order by k.last_rejected_at desc;

-- name: RunCountsByDay :many
-- Runs with a span received in the range, per UTC day of their first start; the runs whose first start is outside the
-- range are one row with an empty day. The range narrows the spans first; each run's first start is one probe of
-- span_pipeline_idx. The steps of the runs (PipelineStepFigures) take the same runs: change the two together.
select case when m.s >= @from_at::timestamptz and m.s < @to_at::timestamptz
            then to_char(m.s at time zone 'UTC', 'YYYY-MM-DD') else '' end::text as day, count(*)::int as runs
from (
  select distinct run_span.pipeline_ref from span run_span
  where run_span.tenant_id = @tenant_id and run_span.project_id = @project_id and run_span.environment_id = @environment_id
    and run_span.pipeline_ref is not null
    and run_span.received_at >= @from_at::timestamptz and run_span.received_at < @to_at::timestamptz
) c
cross join lateral (
  select min(first_span.started_at) as s from span first_span
  where first_span.tenant_id = @tenant_id and first_span.project_id = @project_id and first_span.environment_id = @environment_id
    and first_span.pipeline_ref = c.pipeline_ref and first_span.received_at >= @floor_at::timestamptz
) m
where m.s is not null
group by 1;

-- name: ArtifactsDeclared :one
-- Whether any artifact, and any document, was declared in the environment.
select exists (select 1 from span_artifact_ref a
               join span s on s.id = a.span_id
               where a.tenant_id = @tenant_id and a.project_id = @project_id and a.environment_id = @environment_id
                 and a.artifact_kind <> '' and s.received_at >= @floor_at::timestamptz)::boolean as found,
       exists (select 1 from span_artifact_ref a
               join span s on s.id = a.span_id
               where a.tenant_id = @tenant_id and a.project_id = @project_id and a.environment_id = @environment_id
                 and a.artifact_kind = 'document' and s.received_at >= @floor_at::timestamptz)::boolean as documents;

-- name: ArtifactsFirstSeen :many
-- The artifacts a span named for the first time in the range, per kind and UTC day: the first time is the first span
-- (by received_at) of the environment that names it, so an artifact first seen before the range is not new.
select n.kind, to_char(n.first_at at time zone 'UTC', 'YYYY-MM-DD')::text as day, count(*)::int as n
from (
  select c.kind, c.ref, f.first_at
  from (
    select distinct r.artifact_kind as kind, r.artifact_ref as ref
    from span_artifact_ref r join span s on s.id = r.span_id
    where r.tenant_id = @tenant_id and r.project_id = @project_id and r.environment_id = @environment_id
      and r.artifact_kind <> '' and s.received_at >= @from_at::timestamptz and s.received_at < @to_at::timestamptz) c
  cross join lateral (
    select min(first_span.received_at) as first_at
    from span_artifact_ref first_ref join span first_span on first_span.id = first_ref.span_id
    where first_ref.tenant_id = @tenant_id and first_ref.project_id = @project_id and first_ref.environment_id = @environment_id
      and first_ref.artifact_kind = c.kind and first_ref.artifact_ref = c.ref and first_span.received_at >= @floor_at::timestamptz) f
  where f.first_at >= @from_at::timestamptz and f.first_at < @to_at::timestamptz) n
group by 1, 2;

-- name: ArtifactVersionsFirstSeen :many
-- The same for the versions of the artifacts (hash, else label), and the documents that got a version after their
-- first one.
select n.kind, to_char(n.first_at at time zone 'UTC', 'YYYY-MM-DD')::text as day, count(*)::int as n,
       (array_agg(distinct n.ref) filter (where n.kind = 'document' and exists (
         select 1 from span_artifact_ref p join span sp on sp.id = p.span_id
         where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id
           and p.artifact_kind = 'document' and p.artifact_ref = n.ref
           and coalesce(nullif(p.version_hash, ''), nullif(p.version_label, '')) is not null
           and coalesce(nullif(p.version_hash, ''), nullif(p.version_label, '')) <> n.version
           and sp.received_at >= @floor_at::timestamptz and sp.received_at < n.first_at)))::text[] as updated
from (
  select c.kind, c.ref, c.version, f.first_at
  from (
    select distinct r.artifact_kind as kind, r.artifact_ref as ref,
           coalesce(nullif(r.version_hash, ''), nullif(r.version_label, '')) as version
    from span_artifact_ref r join span s on s.id = r.span_id
    where r.tenant_id = @tenant_id and r.project_id = @project_id and r.environment_id = @environment_id
      and r.artifact_kind <> '' and s.received_at >= @from_at::timestamptz and s.received_at < @to_at::timestamptz
      and coalesce(nullif(r.version_hash, ''), nullif(r.version_label, '')) is not null) c
  cross join lateral (
    select min(first_span.received_at) as first_at
    from span_artifact_ref first_ref join span first_span on first_span.id = first_ref.span_id
    where first_ref.tenant_id = @tenant_id and first_ref.project_id = @project_id and first_ref.environment_id = @environment_id
      and first_ref.artifact_kind = c.kind and first_ref.artifact_ref = c.ref
      and coalesce(nullif(first_ref.version_hash, ''), nullif(first_ref.version_label, '')) is not distinct from c.version
      and first_span.received_at >= @floor_at::timestamptz) f
  where f.first_at >= @from_at::timestamptz and f.first_at < @to_at::timestamptz) n
group by 1, 2;

-- name: ChunkWritesInRange :one
-- Chunk writes (insert, update) and deletes of the index events received in the range, from the latest version of each
-- upsert and delete step span that did not fail; found is whether the range holds any event.
with lw as materialized (
  select sp.id, sp.step_kind
  from span sp
  where sp.tenant_id = @tenant_id and sp.project_id = @project_id and sp.environment_id = @environment_id
    and sp.step_kind in ('upsert', 'delete') and sp.status <> 'error'
    and sp.received_at < @to_at::timestamptz and sp.received_at >= @from_at::timestamptz
    and not exists (select 1 from span l where l.tenant_id = @tenant_id and l.project_id = @project_id
      and l.environment_id = @environment_id and l.trace_id = sp.trace_id and l.span_id = sp.span_id and l.seq > sp.seq))
select (count(*) filter (where sp.step_kind <> 'delete'))::int as written,
       (count(*) filter (where sp.step_kind = 'delete'))::int as deleted,
       (count(*) > 0)::boolean as found
from lw sp
join span_chunk c on c.span_id = sp.id
  and c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id;

-- name: ChunkWritesEver :one
-- Whether the environment ever had an index event (inside the retention floor).
select exists (
  select 1
  from span sp
  join span_chunk c on c.span_id = sp.id
    and c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id
  where sp.tenant_id = @tenant_id and sp.project_id = @project_id and sp.environment_id = @environment_id
    and sp.step_kind in ('upsert', 'delete') and sp.status <> 'error' and sp.received_at >= @floor_at::timestamptz
    and not exists (select 1 from span l where l.tenant_id = @tenant_id and l.project_id = @project_id
      and l.environment_id = @environment_id and l.trace_id = sp.trace_id and l.span_id = sp.span_id and l.seq > sp.seq)
)::boolean as found;

-- name: LastActivity :many
-- The start of the newest activity span of the environment: one backward probe of index span_activity_started_idx
-- (started_at descending, same predicate as I1), with the retention floor as a filter.
select s.started_at
from span s
where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
  and s.started_at is not null
  and s.received_at >= @floor_at::timestamptz
  and (s.turn_kind = 'agent' or s.llm_operation is not null or s.tool_name is not null or s.tool_kind is not null)
order by s.started_at desc limit 1;

-- name: TurnsByDay :many
-- The turns of the window turn set (step turns are not counted) per UTC day of their start, and over all the days
-- (`is_total`). With `whole_range` every turn of the window counts: one that starts outside the bucket range has no
-- day (''), one with no start goes to the day it was received, and each day carries the latency. A turn lasts from
-- the start to the end of its agent span; a trace turn over all the spans of its trace. Without it only the turns that
-- start inside [bucket_from, bucket_last] count and there is no latency.
-- With `bucket_seconds` above 0 the turns are counted per bucket of that many seconds (aligned with the epoch) of the
-- time they were received instead of per day, and `day` is the start of the bucket in epoch seconds.
-- `whole_range` also adds, per agent and per service (`dim`), the turns of each one (`key`) in total and per day: the
-- agent of the agent span, and the service of the turn span, which for a trace turn is the first root span of the
-- trace, or its earliest span when no root was received. `list_turns` also returns the agent turns as one JSON list
-- (`dim` is 'turns') of [trace id, start, agent, agent name], for the reads that place a call in its turn. Each extra part costs nothing unless asked for.
with recursive act as materialized (
  select distinct on (s.trace_id, s.span_id)
         s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.ended_at, s.received_at, s.turn_kind,
         s.tool_name, s.tool_kind,
         case when @whole_range::boolean or @list_turns::boolean then coalesce(s.agent_name, s.agent_key) end as agent,
         case when @whole_range::boolean or @list_turns::boolean then s.agent_name end as agent_name,
         case when @whole_range::boolean then nullif(s.service_name, '') end as service
  from span s
  where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
    and s.received_at >= @from_at::timestamptz and s.received_at < @to_at::timestamptz
    and (s.turn_kind = 'agent' or s.llm_operation is not null or s.tool_name is not null or s.tool_kind is not null)
  order by s.trace_id, s.span_id, s.seq desc),
sub_up(id, trace_id, next, state, depth) as (
  select a.id, a.trace_id, a.parent_span_id, 0, 0 from act a where a.turn_kind = 'agent' and a.parent_span_id is not null
  union all
  select u.id, u.trace_id, p.parent_span_id,
         case when p.turn_kind = 'agent' or p.tool_kind is not null then 1
              when p.step_name is not null then 2 else 0 end,
         u.depth + 1
  from sub_up u cross join lateral (
    select p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    from span p
    where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id
      and p.received_at >= @floor_at::timestamptz
      and p.trace_id = u.trace_id and p.span_id = u.next
    order by p.seq desc nulls last limit 1) p
  where u.state = 0 and u.next is not null and u.depth < 32),
sub_roots as (select distinct id from sub_up where state = 1),
agent_turn as (
  select a.trace_id, a.started_at, a.ended_at, a.received_at, false as trace_turn, a.agent, a.agent_name, a.service
  from act a
  left join act p on p.trace_id = a.trace_id and p.span_id = a.parent_span_id
                 and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null)
  where a.turn_kind = 'agent' and p.span_id is null and not exists (select 1 from sub_roots r where r.id = a.id)),
turns as (
  select * from agent_turn
  union all
  select a.trace_id, min(a.started_at), null::timestamptz, min(a.received_at), true, null::text, null::text, null::text
  from act a group by a.trace_id
  having not exists (select 1 from agent_turn t where t.trace_id = a.trace_id)),
timed as (
  select case when @bucket_seconds::bigint > 0
              then (floor(extract(epoch from t.received_at) / @bucket_seconds::bigint) * @bucket_seconds::bigint)::bigint::text
              when coalesce(t.started_at, t.received_at) between @bucket_from::timestamptz and @bucket_last::timestamptz
              then to_char(coalesce(t.started_at, t.received_at) at time zone 'UTC', 'YYYY-MM-DD') end as day,
         case when not @whole_range::boolean then null
              when t.trace_turn and whole.ended_at >= whole.started_at
                then extract(epoch from whole.ended_at - whole.started_at) * 1000
              when not t.trace_turn and t.ended_at >= t.started_at
                then extract(epoch from t.ended_at - t.started_at) * 1000
         end::float8 as ms,
         t.agent, t.agent_name, case when t.trace_turn then nullif(whole.service, '') else t.service end as service
  from turns t
  left join lateral (
    select min(v.started_at) as started_at, max(v.ended_at) as ended_at,
           (array_agg(v.service_name order by (v.parent_span_id is not null), v.started_at nulls last, v.span_id))[1]
             as service
    from (
      select distinct on (x.span_id) x.started_at, x.ended_at, x.span_id, x.parent_span_id, x.service_name
      from span x
      where x.tenant_id = @tenant_id and x.project_id = @project_id and x.environment_id = @environment_id
        and x.trace_id = t.trace_id and x.received_at >= @floor_at::timestamptz
        and @whole_range::boolean and t.trace_turn
      order by x.span_id, x.seq desc nulls last) v) whole on true
  where @whole_range::boolean
     or (t.started_at >= @bucket_from::timestamptz and t.started_at <= @bucket_last::timestamptz))
select (grouping(d.day) = 1)::boolean as is_total, coalesce(d.day, '')::text as day,
       ''::text as dim, null::text as key, null::text as name, null::jsonb as turn_list,
       count(*)::bigint as turns, count(d.ms)::bigint as measured,
       coalesce(min(d.ms), 0)::float8 as min_ms, coalesce(avg(d.ms), 0)::float8 as avg_ms,
       coalesce(max(d.ms), 0)::float8 as max_ms,
       coalesce(percentile_cont(0.95) within group (order by d.ms), 0)::float8 as p95_ms,
       coalesce(percentile_cont(0.99) within group (order by d.ms), 0)::float8 as p99_ms
from timed d
group by grouping sets ((), (d.day))
union all
select (grouping(k.day) = 1)::boolean, coalesce(k.day, '')::text, k.dim, k.key, min(k.name), null::jsonb,
       count(*)::bigint, 0::bigint, 0::float8, 0::float8, 0::float8, 0::float8, 0::float8
from (
  select 'agent'::text as dim, a.agent as key, a.agent_name as name, a.day from timed a
  where @whole_range::boolean and @bucket_seconds::bigint = 0
  union all
  select 'service'::text, v.service, v.service, v.day from timed v
  where @whole_range::boolean and @bucket_seconds::bigint = 0) k
group by grouping sets ((k.dim, k.key), (k.dim, k.key, k.day))
union all
select false, ''::text, 'turns'::text, null::text, null::text,
       jsonb_agg(jsonb_build_array(l.trace_id, l.started_at, l.agent, l.agent_name)),
       0::bigint, 0::bigint, 0::float8, 0::float8, 0::float8, 0::float8, 0::float8
from agent_turn l
where @list_turns::boolean
having @list_turns::boolean;

-- name: WindowFigures :many
-- Every figure of Health that reads the turns and calls of the range, in one statement: the turn count, the logical
-- calls (a client and server pair counting once), the turns without retrieval per agent and the failed tool calls per
-- tool with the newest turn. With `by_day` it also returns the turns, the tool calls and the retrieval calls of the
-- range in total, per UTC day of their start and per name (`unit_turn`, `unit_tool`, `unit_retrieval`), with their
-- latency and how many are bad: a turn answered without retrieval, a call that failed. A call lasts from its earliest
-- start to its latest end; with no start it goes to the day it was received; a day outside [bucket_from, bucket_last]
-- is empty. With `bucket_seconds` above 0 the units are instead per bucket of the time they were received, and `day`
-- is the start of the bucket in epoch seconds. A logical call (`g`) has one name, a known one before `unknown`; `judged` marks the turns answered without
-- retrieval.
with recursive act as materialized (
  select distinct on (s.trace_id, s.span_id)
         s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
         s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref,
         s.agent_name, s.agent_key, s.service_name, s.ended_at, s.tool_side, s.tool_remote,
         s.pair_id, s.status, s.tool_status, s.received_at
  from span s
  where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
    and s.received_at >= @from_at::timestamptz and s.received_at < @to_at::timestamptz
    and (s.turn_kind = 'agent' or s.llm_operation is not null or s.tool_name is not null or s.tool_kind is not null)
  order by s.trace_id, s.span_id, s.seq desc),
sub_up(id, trace_id, next, state, depth) as (
  select a.id, a.trace_id, a.parent_span_id, 0, 0 from act a where a.turn_kind = 'agent' and a.parent_span_id is not null
  union all
  select u.id, u.trace_id, p.parent_span_id,
         case when p.turn_kind = 'agent' or p.tool_kind is not null then 1
              when p.step_name is not null then 2 else 0 end,
         u.depth + 1
  from sub_up u cross join lateral (
    select p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    from span p
    where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id
      and p.received_at >= @floor_at::timestamptz
      and p.trace_id = u.trace_id and p.span_id = u.next
    order by p.seq desc nulls last limit 1) p
  where u.state = 0 and u.next is not null and u.depth < 32),
sub_roots as (select distinct id from sub_up where state = 1),
agent_turn as (
  select a.trace_id, a.span_id as turn_span, a.started_at, coalesce(a.agent_name, a.agent_key) as agent,
         false as trace_turn, a.span_id as ref_span, a.agent_name
  from act a
  left join act p on p.trace_id = a.trace_id and p.span_id = a.parent_span_id
                 and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null)
  where a.turn_kind = 'agent' and p.span_id is null and not exists (select 1 from sub_roots r where r.id = a.id)),
turns as materialized (
  select * from agent_turn
  union all
  select a.trace_id, null::text, min(a.started_at), null::text, true,
         (array_agg(a.span_id order by (a.parent_span_id is not null), a.started_at nulls last, a.span_id))[1],
         null::text
  from act a group by a.trace_id
  having not exists (select 1 from agent_turn t where t.trace_id = a.trace_id)),
raw_calls as (
  select distinct on (a.id) a.id, a.trace_id, a.span_id, a.parent_span_id, a.started_at, a.ended_at as ended_at,
         coalesce(a.tool_kind, 'tool') as kind, coalesce(a.tool_name, 'unknown') as name,
         coalesce(a.tool_side, 'client') as side, coalesce(a.tool_remote, false) as remote, a.pair_id,
         coalesce(a.tool_status, a.status) as status, t.turn_span, t.agent,
         (coalesce(a.tool_kind, 'tool') = 'tool' or (coalesce(a.tool_kind, 'tool') = 'retrieval' and a.tool_name is not null and a.tool_name <> 'retrieval')) as is_tool
  from act a join turns t on t.trace_id = a.trace_id
  where a.tool_name is not null or a.tool_kind is not null
  order by a.id, (t.turn_span is not null and t.started_at <= a.started_at) desc, t.started_at desc nulls last),
pair_twin_raw as materialized (
      select distinct on (s.trace_id, s.span_id) s.trace_id, s.span_id, c.span_id as client_span_id
      from raw_calls s
      join raw_calls c on c.trace_id = s.trace_id and (c.side = 'client' and c.pair_id is null and c.span_id <> s.span_id
        and (c.span_id = s.parent_span_id
          or (coalesce(c.name, 'unknown') = coalesce(s.name, 'unknown')
            and c.started_at <= s.started_at and c.ended_at >= s.ended_at)))
      where s.side = 'server' and s.pair_id is null
      order by s.trace_id, s.span_id, (c.span_id = s.parent_span_id) desc, c.started_at desc nulls last, c.span_id),
    pair_twin_transport as materialized (
      select t.trace_id, t.span_id, h.span_id as client_span_id, h.pair_id as host_pair_id,
             t.pair_id as pair_id
      from raw_calls t join raw_calls h on h.trace_id = t.trace_id and (coalesce(t.side, 'client') = 'client'
        and coalesce(t.name, 'unknown') = 'unknown'
        and coalesce(h.side, 'client') = 'client'
        and h.span_id = t.parent_span_id
        and h.span_id <> t.span_id)),
    pair_twin_partner as materialized (
      select distinct on (p.trace_id, p.span_id) p.trace_id, p.span_id, t.client_span_id, t.host_pair_id
      from pair_twin_transport t
      join raw_calls p on p.trace_id = t.trace_id and p.pair_id = t.pair_id and p.span_id <> t.span_id
      where t.pair_id is not null
        and not exists (select 1 from pair_twin_transport x where x.trace_id = p.trace_id and x.span_id = p.span_id)
      order by p.trace_id, p.span_id, t.span_id),
    pair_twin as materialized (
      select r.trace_id, r.span_id, coalesce(t.client_span_id, r.client_span_id) as client_span_id,
             case when t.client_span_id is not null then t.host_pair_id end as host_pair_id
      from pair_twin_raw r left join pair_twin_transport t on t.trace_id = r.trace_id and t.span_id = r.client_span_id
      union all
      select trace_id, span_id, client_span_id, host_pair_id from pair_twin_transport
      union all
      select trace_id, span_id, client_span_id, host_pair_id from pair_twin_partner),
keyed_calls as (
  select c.*,
         (case when w.client_span_id is not null
                    then coalesce('pair:' || w.host_pair_id, 'call:' || w.client_span_id)
                   when c.pair_id is not null then 'pair:' || c.pair_id
                   else 'call:' || c.span_id end) as lkey
  from raw_calls c left join pair_twin w on w.trace_id = c.trace_id and w.span_id = c.span_id),
calls as materialized (
  select c.*, bool_or(c.side = 'server') over (partition by c.trace_id, c.turn_span, c.lkey) as has_server_twin
  from keyed_calls c),
trace_facts as materialized (
  select a.trace_id, min(a.conversation_key) as conv, bool_or(a.end_user_ref is not null) as has_user
  from act a group by a.trace_id),
tstat as (
  select t.trace_id, t.turn_span, t.started_at, t.agent, t.trace_turn, t.ref_span, t.agent_name,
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
           f.conv, f.has_user),
judged as (
  select t.*, (not t.has_retrieval and not t.has_unlinked
    and (not t.trace_turn or t.has_client)
    and (t.agent is null or t.agent in (select r.agent from tstat r where r.has_retrieval and r.agent is not null))
    and not t.has_action) as unretrieved
  from tstat t),
g as (
  select c.trace_id, c.turn_span, bool_or(c.is_tool) as tool, bool_or(c.status = 'error') as errored,
         bool_or(c.is_tool and c.status = 'error') as tool_failed,
         (array_agg(c.name order by (c.name = 'unknown'), c.is_tool desc, (c.side = 'server') desc, c.id))[1] as name,
         min(c.started_at) as started_at, max(c.ended_at) as ended_at, min(c.id) as first_id
  from calls c group by c.trace_id, c.turn_span, c.lkey),
failed as (
  select g.trace_id, t.ref_span, t.trace_turn, t.started_at, g.name as tool
  from g join tstat t on t.trace_id = g.trace_id and t.turn_span is not distinct from g.turn_span
  where g.tool_failed),
units as (
  select 'unit_turn'::text as unit, coalesce(t.started_at, a.received_at) as at, a.received_at, null::text as name,
         t.unretrieved as bad, null::float8 as ms
  from judged t
  join act a on a.trace_id = t.trace_id and a.span_id = t.ref_span
  union all
  select case when g.tool then 'unit_tool' else 'unit_retrieval' end, coalesce(g.started_at, a.received_at),
         a.received_at, g.name,
         case when g.tool then g.tool_failed else g.errored end,
         case when g.ended_at >= g.started_at then extract(epoch from g.ended_at - g.started_at) * 1000 end::float8
  from g join act a on a.id = g.first_id),
dated as (
  select u.unit, u.name, u.bad, u.ms,
         case when @bucket_seconds::bigint > 0
              then (floor(extract(epoch from u.received_at) / @bucket_seconds::bigint) * @bucket_seconds::bigint)::bigint::text
              when u.at between @bucket_from::timestamptz and @bucket_last::timestamptz
              then to_char(u.at at time zone 'UTC', 'YYYY-MM-DD') end as day
  from units u
  where @by_day::boolean)
select 'turns'::text as k, count(*)::bigint as n, null::text as agent, null::text as agent_name,
       null::text as tool, null::text as trace_id, null::text as span, null::boolean as trace_turn, false as by_day, false as by_name, ''::text as day, 0::bigint as bad, 0::bigint as measured,
       0::float8 as min_ms, 0::float8 as avg_ms, 0::float8 as max_ms, 0::float8 as p95_ms, 0::float8 as p99_ms
from turns
union all
select 'tool_calls', count(*), null::text, null::text, null::text, null::text, null::text, null::boolean, false, false, '', 0, 0, 0, 0, 0, 0, 0
from g where tool
union all
select 'other_calls', count(*), null::text, null::text, null::text, null::text, null::text, null::boolean, false, false, '', 0, 0, 0, 0, 0, 0, 0
from g where not tool
union all
select 'failed_other', count(*), null::text, null::text, null::text, null::text, null::text, null::boolean, false, false, '', 0, 0, 0, 0, 0, 0, 0
from g where errored and not tool
union all
select 'no_retrieval', count(*), t.agent, min(t.agent_name), null::text, null::text, null::text, null::boolean, false, false, '', 0, 0, 0, 0, 0, 0, 0
from judged t where t.unretrieved group by t.agent
union all
select 'failed_tool', count(*), null::text, null::text, f.tool,
       (array_agg(f.trace_id order by f.started_at desc nulls last, f.trace_id))[1],
       (array_agg(f.ref_span order by f.started_at desc nulls last, f.trace_id))[1],
       (array_agg(f.trace_turn order by f.started_at desc nulls last, f.trace_id))[1], false, false, '', 0, 0, 0, 0, 0, 0, 0
from failed f group by f.tool
union all
select d.unit, count(*), null::text, null::text, d.name, null::text, null::text, null::boolean,
       (grouping(d.day) = 0)::boolean, (grouping(d.name) = 0)::boolean, coalesce(d.day, '')::text,
       count(*) filter (where d.bad)::bigint, count(d.ms)::bigint,
       coalesce(min(d.ms), 0)::float8, coalesce(avg(d.ms), 0)::float8, coalesce(max(d.ms), 0)::float8,
       coalesce(percentile_cont(0.95) within group (order by d.ms), 0)::float8,
       coalesce(percentile_cont(0.99) within group (order by d.ms), 0)::float8
from dated d
group by grouping sets ((d.unit), (d.unit, d.day), (d.unit, d.name));

-- name: TraceRootSpans :many
-- The turn span of a trace turn is the trace's earliest parentless span, which need not be an activity span.
select distinct on (s.trace_id) s.trace_id, s.span_id
from span s
where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
  and s.received_at >= @floor_at::timestamptz and s.trace_id = any(@trace_ids::text[])
order by s.trace_id, (s.parent_span_id is not null), s.started_at nulls last, s.span_id;

-- name: ListAgents :many
-- The agents with a turn span received in the window: the distinct agent id (agent name, else agent key) of the turn
-- spans that are no sub-agent (walking up the parent chain, an agent or tool span comes before any step span).
with recursive cand as (
  select s.id, s.trace_id, s.span_id, s.parent_span_id, s.turn_kind, s.agent_name, s.agent_key
  from span s
  where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
    and s.received_at >= @from_at::timestamptz and s.received_at < @to_at::timestamptz
    and s.turn_kind = 'agent' and coalesce(s.agent_name, s.agent_key) is not null),
sub_up(id, trace_id, next, state, depth) as (
  select a.id, a.trace_id, a.parent_span_id, 0, 0 from cand a where a.turn_kind = 'agent' and a.parent_span_id is not null
  union all
  select u.id, u.trace_id, p.parent_span_id,
         case when p.turn_kind = 'agent' or p.tool_kind is not null then 1
              when p.step_name is not null then 2 else 0 end,
         u.depth + 1
  from sub_up u cross join lateral (
    select p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    from span p
    where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id
      and p.received_at >= @floor_at::timestamptz
      and p.trace_id = u.trace_id and p.span_id = u.next
    order by p.seq desc nulls last limit 1) p
  where u.state = 0 and u.next is not null and u.depth < 32),
sub_roots as (select distinct id from sub_up where state = 1)
select coalesce(c.agent_name, c.agent_key)::text as id,
       coalesce(min(c.agent_name), '')::text as name, (count(c.agent_name) = 0)::boolean as no_name
from cand c
where not exists (select 1 from sub_roots r where r.id = c.id)
group by 1
order by 1
limit 500;

-- name: IDStabilityComparisons :many
-- ID stability of the runs with a write in [from_at, to_at), per id mode: each run against the previous run of the same
-- index, source and unchanged version (same source hash; same version label when either has no hash). A run is the
-- writes of one source version by one pipeline run, else one trace.
-- Attribution of a written chunk, one rule everywhere: source, source hash, version label and id mode are the
-- upsert's; a field it lacks comes from the latest chunk span that declared the chunk id at or before the write. An
-- upsert that names a source takes them only from a declaration of that source. A chunk span declares
-- from a millisecond before its end, never before its start (the clock of a client: see WritesAndPending). A chunk span that names no source
-- declares nothing.
-- Narrowed first by the upserts of the range, then to the source versions that more than one run holds (within
-- retention), and only then are their chunks read. Upserts that name no source need their chunks to find it, so all of
-- theirs are attributed first, in one sort of writes and declarations (never one join of each write with each
-- declaration).
-- The plan must hold for an environment the statistics do not know yet (every estimate is one row): span is read once,
-- the latest version of a span comes from a window over that read, and the statement runs with nested loops off. The
-- latest version is the latest among the upsert and chunk spans: a resend that turned one into another kind of span
-- leaves it standing.
-- A comparison counts only when both runs have the same id mode and carry the text hash of every chunk.
with range_upserts as materialized (
  select sp.step_source_id as source_id
  from span sp
  where sp.tenant_id = @tenant_id and sp.project_id = @project_id and sp.environment_id = @environment_id
    and sp.step_kind = 'upsert' and sp.status <> 'error' and sp.received_at >= @from_at::timestamptz
    and coalesce(sp.ended_at, sp.started_at, sp.received_at) >= @from_at::timestamptz
    and coalesce(sp.ended_at, sp.started_at, sp.received_at) < @to_at::timestamptz
    and sp.step_source_id <> ''),
-- The upsert and chunk spans of the retention, from their own columns: no chunk is read here. The declarations of
-- the chunks of nameless upserts come from these rows too.
history as materialized (
  select h.* from (
    select sp.id, sp.step_kind, sp.status, coalesce(sp.step_source_id, '') as source_id,
           coalesce('run:' || sp.pipeline_ref, 'trace:' || sp.trace_id) as run_ref,
           sp.seq, max(sp.seq) over (partition by sp.trace_id, sp.span_id) as last_seq,
           coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name,
           case when sp.step_kind = 'chunk'
                then coalesce(greatest(sp.ended_at - interval '1 millisecond', sp.started_at), sp.received_at)
                else coalesce(sp.ended_at, sp.started_at, sp.received_at) end as at,
           nullif(sp.step_id_mode, '') as id_mode,
           nullif(sp.step_version_hash, '') as version_hash, nullif(sp.step_version_label, '') as version_label
    from span sp
    where sp.tenant_id = @tenant_id and sp.project_id = @project_id and sp.environment_id = @environment_id
      and sp.step_kind in ('upsert', 'chunk') and sp.received_at >= @floor_at::timestamptz) h
  where h.seq = h.last_seq and h.status <> 'error'),
-- The writes of the upserts that name no source (none: the three steps below cost nothing).
unnamed_writes as materialized (
  select h.seq, h.index_name, c.chunk_id, nullif(c.text_hash, '') as text_hash, h.at as written_at, h.run_ref,
         h.version_label, h.version_hash, h.id_mode
  from history h
  join span_chunk c on c.span_id = h.id
    and c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id
  where h.step_kind = 'upsert' and h.source_id = '' and h.at < @to_at::timestamptz),
unnamed_timeline as (
  select false as is_write, d.seq, c.chunk_id, d.at, nullif(d.source_id, '') as source_id,
         d.version_label, d.version_hash, d.id_mode, null::text as index_name, null::text as text_hash,
         null::text as run_ref
  from (select distinct w.chunk_id from unnamed_writes w) i
  join span_chunk c on c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id
    and c.chunk_id = i.chunk_id
  join history d on d.id = c.span_id and d.step_kind = 'chunk' and d.source_id <> ''
  union all
  select true, w.seq, w.chunk_id, w.written_at, null, w.version_label, w.version_hash, w.id_mode, w.index_name,
         w.text_hash, w.run_ref
  from unnamed_writes w),
-- Each declaration opens a group of its chunk id; the writes after it, or at its time, belong to it.
unnamed_grouped as (
  select t.*, count(*) filter (where not t.is_write)
           over (partition by t.chunk_id collate "C" order by t.at, t.is_write, t.seq) as declaration
  from unnamed_timeline t),
unnamed_keyed as (
  select g.is_write, g.seq, g.at, g.chunk_id, g.index_name, g.text_hash, g.run_ref,
         max(g.source_id) filter (where not g.is_write) over one as source_id,
         coalesce(g.version_label, max(g.version_label) filter (where not g.is_write) over one) as version_label,
         coalesce(g.version_hash, max(g.version_hash) filter (where not g.is_write) over one) as version_hash,
         coalesce(g.id_mode, max(g.id_mode) filter (where not g.is_write) over one) as id_mode
  from unnamed_grouped g
  window one as (partition by g.chunk_id collate "C", g.declaration)),
unnamed as materialized (
  select k.seq, k.at, k.chunk_id, k.index_name, k.text_hash, k.run_ref, k.source_id, k.version_label,
         k.version_hash, k.id_mode
  from unnamed_keyed k
  where k.is_write and k.source_id is not null),
sources as materialized (
  select r.source_id from range_upserts r
  union
  select u.source_id from unnamed u where u.at >= @from_at::timestamptz),
-- Every span that says a run held a version of a source in range; upsert_id only for an upsert that names it.
claims as (
  select h.source_id, h.run_ref, h.version_hash, h.version_label,
         case when h.step_kind = 'upsert' then h.id end as upsert_id, h.step_kind = 'chunk' as declared
  from history h
  where h.source_id in (select s.source_id from sources s)
  union all
  select u.source_id, u.run_ref, u.version_hash, u.version_label, null, false
  from unnamed u
  where u.source_id in (select s.source_id from sources s)),
-- A named upsert that lacks a hash or a label, which a chunk span of its source may give, can hold any version.
completed as (
  select c.*,
         c.upsert_id is not null
           and ((c.version_hash is null and bool_or(c.declared and c.version_hash is not null) over per_source)
             or (c.version_label is null and bool_or(c.declared and c.version_label is not null) over per_source))
           as any_version
  from claims c
  window per_source as (partition by c.source_id)),
-- One row per claim for its hash and one for its label; either is null when the claim says none.
claim_keys as (
  select c.source_id, c.run_ref, c.upsert_id, 'hash:' || c.version_hash as version_key, c.any_version
  from completed c
  union all
  select c.source_id, c.run_ref, c.upsert_id, 'label:' || c.version_label, false
  from completed c),
-- Two runs of a source, or of one of its versions, exist when the lowest and the highest run differ. An upsert that
-- can hold any version makes every run of its source a candidate: the run it is compared with may name one version.
repeated as (
  select k.source_id, k.run_ref, k.upsert_id,
         (k.version_key is not null and min(k.run_ref) over per_version <> max(k.run_ref) over per_version)
           or (bool_or(k.any_version) over per_source
             and min(k.run_ref) over per_source <> max(k.run_ref) over per_source) as again
  from claim_keys k
  window per_source as (partition by k.source_id),
         per_version as (partition by k.source_id, k.version_key)),
-- Whole runs: one upsert of a run with a repeated version brings the others of the run and source.
qualified as materialized (
  select r.source_id, r.upsert_id, bool_or(r.again) over (partition by r.source_id, r.run_ref) as again
  from repeated r),
candidates as materialized (
  select distinct q.upsert_id as id
  from qualified q
  where q.upsert_id is not null and q.again),
writes as materialized (
  select h.seq, h.index_name, c.chunk_id, nullif(c.text_hash, '') as text_hash, h.at as written_at, h.run_ref,
         h.source_id, h.version_label, h.version_hash, h.id_mode
  from candidates k
  join history h on h.id = k.id
  join span_chunk c on c.span_id = h.id
    and c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id
  where h.at < @to_at::timestamptz),
declarations as (
  select d.seq, c.chunk_id, d.at as declared_at, d.source_id, d.version_label, d.version_hash, d.id_mode
  from (select distinct w.chunk_id, w.source_id from writes w) i
  join span_chunk c on c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id
    and c.chunk_id = i.chunk_id
  join history d on d.id = c.span_id and d.source_id = i.source_id and d.step_kind = 'chunk'),
timeline as (
  select false as is_write, d.seq, d.chunk_id, d.declared_at as at, d.source_id, d.version_label, d.version_hash,
         d.id_mode, null::text as index_name, null::text as text_hash, null::text as run_ref
  from declarations d
  union all
  select true, w.seq, w.chunk_id, w.written_at, w.source_id, w.version_label, w.version_hash,
         w.id_mode, w.index_name, w.text_hash, w.run_ref
  from writes w),
-- The same grouping, by chunk id and source: a named upsert only hears the declarations of its source.
grouped as (
  select t.*, count(*) filter (where not t.is_write)
           over (partition by t.chunk_id collate "C", t.source_id order by t.at, t.is_write, t.seq) as declaration
  from timeline t),
keyed as (
  select g.is_write, g.seq, g.at, g.chunk_id, g.index_name, g.text_hash, g.run_ref, g.source_id,
         coalesce(g.version_label, max(g.version_label) filter (where not g.is_write) over one) as version_label,
         coalesce(g.version_hash, max(g.version_hash) filter (where not g.is_write) over one) as version_hash,
         coalesce(g.id_mode, max(g.id_mode) filter (where not g.is_write) over one) as id_mode
  from grouped g
  window one as (partition by g.chunk_id collate "C", g.source_id, g.declaration)),
attributed as (
  select k.index_name, k.source_id, k.run_ref, k.chunk_id, k.text_hash, k.version_hash, k.version_label, k.id_mode,
         k.at, k.seq
  from keyed k
  where k.is_write
  union all
  select u.index_name, u.source_id, u.run_ref, u.chunk_id, u.text_hash, u.version_hash, u.version_label, u.id_mode,
         u.at, u.seq
  from unnamed u
  where u.source_id in (select q.source_id from qualified q where q.again)),
-- Within a run and source, a write without hash takes the hash of the writes with its label, when there is only one.
hashed as (
  select a.index_name, a.source_id, a.run_ref, a.chunk_id, a.text_hash, a.version_label, a.id_mode, a.at, a.seq,
         coalesce(a.version_hash,
           case when a.version_label is not null and min(a.version_hash) over labelled = max(a.version_hash) over labelled
                then min(a.version_hash) over labelled end) as version_hash
  from attributed a
  window labelled as (partition by a.index_name, a.source_id, a.run_ref, a.version_label)),
run_chunks as (
  select h.*, coalesce(h.version_hash, h.version_label) as version
  from hashed h
  where coalesce(h.version_hash, h.version_label) is not null),
-- From here on no join: the planner cannot estimate these rows, and a nested loop over them does not scale.
timed as (
  select r.*, min(r.at) over run as first_at, min(r.seq) over run as first_seq,
         row_number() over (partition by r.index_name, r.source_id, r.version, r.run_ref, r.chunk_id
                            order by r.at desc, r.seq desc) as recency
  from run_chunks r
  window run as (partition by r.index_name, r.source_id, r.version, r.run_ref)),
-- A chunk id written twice by a run counts once, with its last text. Runs are ordered by their first write of the
-- source version, then by ledger arrival; ref_no tells the pipeline run, which is never compared with itself.
numbered as materialized (
  select t.*, dense_rank() over (order by t.first_at, t.first_seq, t.index_name, t.source_id, t.version, t.run_ref) as run_no,
         dense_rank() over (order by t.index_name, t.source_id, t.run_ref) as ref_no
  from timed t
  where t.recency = 1),
runs as (
  select n.run_no, n.ref_no, n.index_name, n.source_id, max(n.version_hash) as version_hash,
         max(n.version_label) as version_label, max(n.id_mode) as id_mode, max(n.at) as last_at
  from numbered n
  group by n.run_no, n.ref_no, n.index_name, n.source_id),
moded as (
  select r.*, array[r.run_no, r.ref_no,
                    case r.id_mode when 'default' then 1 when 'deterministic' then 2 else 0 end] as run_mode
  from runs r),
-- The latest earlier run of another pipeline run, with the same version: the same hash, or the same label when
-- either run has no hash. A window cannot skip the rows of the own pipeline run, so each run of a label also carries
-- the latest earlier one that is not of its own pipeline run: when the latest earlier one is of the same pipeline run
-- as the run that looks back, that one is taken. One pipeline run has several runs under a label only when it wrote
-- several hashes for it, and their runs are next to each other or apart: each island of them shares the run before it.
stepped as (
  select r.*, lag(r.run_mode) over labelled as before,
         lag(r.run_mode) over (partition by r.index_name, r.source_id, r.version_label, r.version_hash is null
                               order by r.run_no) as before_unhashed
  from moded r
  window labelled as (partition by r.index_name, r.source_id, r.version_label order by r.run_no)),
islands as (
  select s.*, count(*) filter (where s.before[2] is distinct from s.ref_no)
                over (partition by s.index_name, s.source_id, s.version_label order by s.run_no) as island
  from stepped s),
-- Six places: the run (order, pipeline run, mode), then the latest earlier one of another pipeline run.
chained as (
  select i.*,
         i.run_mode || coalesce(max(i.before) filter (where i.before[2] is distinct from i.ref_no) over one,
                                array[null, null, null]::bigint[]) as any_run,
         i.run_mode || coalesce(i.before_unhashed, array[null, null, null]::bigint[]) as unhashed_run
  from islands i
  window one as (partition by i.index_name, i.source_id, i.version_label, i.island)),
looked as (
  select r.run_no, r.id_mode, r.last_at, r.ref_no, r.version_hash, r.version_label, r.run_mode[3] as mode_code,
         max(r.run_mode) over by_hash as of_hash,
         max(r.any_run) over by_label as of_label,
         max(r.unhashed_run) filter (where r.version_hash is null) over by_label as of_unhashed
  from chained r
  window by_hash as (partition by r.index_name, r.source_id, r.version_hash order by r.run_no
                     range between unbounded preceding and 1 preceding),
         by_label as (partition by r.index_name, r.source_id, r.version_label order by r.run_no
                      range between unbounded preceding and 1 preceding)),
matched as (
  select l.run_no, l.id_mode, l.last_at, l.mode_code,
         case when l.version_hash is null
              then case when l.version_label is null then null
                        when l.of_label[2] <> l.ref_no then l.of_label[1:3]
                        when l.of_label[4] is not null then l.of_label[4:6] end
              else greatest(l.of_hash,
                     case when l.version_label is null then null
                          when l.of_unhashed[2] <> l.ref_no then l.of_unhashed[1:3]
                          when l.of_unhashed[4] is not null then l.of_unhashed[4:6] end) end as previous
  from looked l),
pairs as materialized (
  select m.run_no, m.previous[1] as previous_no, m.id_mode
  from matched m
  where m.previous[3] = m.mode_code and m.last_at >= @from_at::timestamptz),
-- Each chunk of a run learns the runs that compare themselves with it.
linked as (
  select x.run_no, x.chunk_id, x.text_hash,
         array_agg(x.successor) filter (where x.successor is not null) over (partition by x.run_no) as successors
  from (select n.run_no, n.chunk_id, n.text_hash, null::bigint as successor from numbered n
        union all
        select p.previous_no, null, null, p.run_no from pairs p) x),
sides as (
  select u.successor as run_no, l.chunk_id, l.text_hash, true as before
  from linked l cross join lateral unnest(l.successors) u(successor)
  where l.chunk_id is not null
  union all
  select l.run_no, l.chunk_id, l.text_hash, false from linked l where l.chunk_id is not null),
chunks as (
  select d.run_no, d.text_hash, bool_or(d.before) as was_there, bool_or(not d.before) as is_there
  from sides d
  group by d.run_no, d.text_hash, d.chunk_id),
texts as (
  select c.run_no, c.text_hash, c.was_there, c.is_there,
         bool_or(c.is_there) over (partition by c.run_no, c.text_hash) as text_again
  from chunks c),
-- One row per compared run: hashed only when every chunk of the run and of the one before it carries a text hash.
compared as (
  select f.run_no, max(f.id_mode) as id_mode, bool_and(f.hashed) as hashed,
         sum(f.repeated) as repeated, sum(f.kept) as kept
  from (
    select p.run_no, p.id_mode, true as is_pair, true as hashed, 0 as repeated, 0 as kept from pairs p
    union all
    select t.run_no, null, false, t.text_hash is not null, (t.was_there and t.text_again)::int,
           (t.was_there and t.is_there)::int
    from texts t) f
  group by f.run_no
  having bool_or(f.is_pair))
select coalesce(c.id_mode, '')::text as id_mode, (not bool_and(c.hashed))::boolean as unhashed,
       coalesce(sum(c.repeated) filter (where c.hashed), 0)::bigint as repeated,
       coalesce(sum(c.kept) filter (where c.hashed), 0)::bigint as kept
from compared c
group by 1;

-- name: LastReceived :one
-- When the newest span of the environment was received (inside the retention floor).
select e.received_at from span e
where e.tenant_id = @tenant_id and e.project_id = @project_id and e.environment_id = @environment_id
  and e.received_at >= @floor_at::timestamptz
order by e.received_at desc limit 1;

-- name: RejectedKeyBuckets :many
-- The keys whose last rejection is in the window, per bucket of `bucket_seconds` (start in epoch seconds).
select (floor(extract(epoch from k.last_rejected_at) / @bucket_seconds::bigint) * @bucket_seconds::bigint)::bigint::text as bucket, count(*)::bigint as keys
from api_key k
where k.tenant_id = @tenant_id and k.project_id = @project_id and k.environment_id = @environment_id
  and k.last_rejected_at >= @from_at::timestamptz and k.last_rejected_at < @to_at::timestamptz
group by 1;

-- name: SilenceBuckets :many
-- For each bucket of `bucket_seconds` from `from_s` to before `to_s` (epoch seconds), the seconds from the newest span
-- received at or before the end of the bucket (capped at `to_s`) to that end. A bucket with no span that old (inside the
-- retention floor) has no row. One index probe per bucket, with no walk of the spans of the range. The ends are made in
-- a fenced subquery: under row security a call such as to_timestamp in the probe would keep it out of the index condition.
select b.at_s::text as bucket, extract(epoch from b.end_at - l.received_at)::float8 as quiet_seconds
from (
  select g.at_s, to_timestamp(least(g.at_s + sqlc.arg('bucket_seconds')::bigint, sqlc.arg('to_s')::bigint)) as end_at
  from generate_series(sqlc.arg('from_s')::bigint, sqlc.arg('to_s')::bigint - 1, sqlc.arg('bucket_seconds')::bigint) as g(at_s)
  offset 0) b
cross join lateral (
  select s.received_at from span s
  where s.tenant_id = sqlc.arg('tenant_id') and s.project_id = sqlc.arg('project_id') and s.environment_id = sqlc.arg('environment_id')
    and s.received_at >= sqlc.arg('floor_at')::timestamptz and s.received_at <= b.end_at
  order by s.received_at desc limit 1) l;
