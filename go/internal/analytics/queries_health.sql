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

-- name: KeyRejections :many
-- The last rejection of each key that has one, newest first. Only the last one is stored.
select k.id, k.name, k.last_rejected_at, k.last_rejection_reason
from api_key k
where k.tenant_id = @tenant_id and k.project_id = @project_id and k.environment_id = @environment_id
  and k.last_rejected_at is not null
order by k.last_rejected_at desc;

-- name: RunCountsByDay :many
-- Runs per UTC start day: the runs with a span received in the range whose first start is in the range too. The
-- range narrows the spans first; each run's first start is one probe of span_pipeline_idx.
select to_char(m.s at time zone 'UTC', 'YYYY-MM-DD')::text as day, count(*)::int as runs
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
where m.s >= @from_at::timestamptz and m.s < @to_at::timestamptz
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
-- The start of the newest activity span of the environment. Narrow first: the last 1000 spans received (one backward
-- probe of index I1, which covers started_at), then the latest of their start. The newest received span is not always
-- the newest started one (spans arrive out of order), so the latest is taken over a small batch, not over the first row.
select r.started_at
from (
  select s.started_at
  from span s
  where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
    and s.received_at >= @floor_at::timestamptz
    and (s.turn_kind = 'agent' or s.llm_operation is not null or s.tool_name is not null or s.tool_kind is not null)
  order by s.received_at desc limit 1000
) r
where r.started_at is not null
order by r.started_at desc limit 1;

-- name: TurnsByDay :many
-- Turns per UTC day of their start, over the window turn set (step turns are not counted).
with recursive act as materialized (
  select distinct on (s.trace_id, s.span_id)
         s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
         s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref,
         s.agent_name, s.agent_key, s.service_name, s.ended_at, s.tool_side, s.tool_remote,
         s.pair_id, s.status, s.tool_status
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
         false as trace_turn, a.span_id as ref_span, a.agent_name, a.service_name as agent_service
  from act a
  left join act p on p.trace_id = a.trace_id and p.span_id = a.parent_span_id
                 and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null)
  where a.turn_kind = 'agent' and p.span_id is null and not exists (select 1 from sub_roots r where r.id = a.id)),
turns as materialized (
  select * from agent_turn
  union all
  select a.trace_id, null::text, min(a.started_at), null::text, true,
         (array_agg(a.span_id order by (a.parent_span_id is not null), a.started_at nulls last, a.span_id))[1],
         null::text, null::text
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
           t.agent_service, f.conv, f.has_user)
select to_char(t.started_at at time zone 'UTC', 'YYYY-MM-DD')::text as day, count(*)::bigint as n
from turns t
where t.started_at >= @day_from::timestamptz and t.started_at < @day_to::timestamptz
group by 1;

-- name: WindowFigures :many
-- Every figure of Health that reads the turns and calls of the range, in one statement: the turn count, the logical
-- calls (a client and server pair counting once), the turns without retrieval per agent and the failed tool calls per
-- tool with the newest turn.
with recursive act as materialized (
  select distinct on (s.trace_id, s.span_id)
         s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
         s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref,
         s.agent_name, s.agent_key, s.service_name, s.ended_at, s.tool_side, s.tool_remote,
         s.pair_id, s.status, s.tool_status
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
         false as trace_turn, a.span_id as ref_span, a.agent_name, a.service_name as agent_service
  from act a
  left join act p on p.trace_id = a.trace_id and p.span_id = a.parent_span_id
                 and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null)
  where a.turn_kind = 'agent' and p.span_id is null and not exists (select 1 from sub_roots r where r.id = a.id)),
turns as materialized (
  select * from agent_turn
  union all
  select a.trace_id, null::text, min(a.started_at), null::text, true,
         (array_agg(a.span_id order by (a.parent_span_id is not null), a.started_at nulls last, a.span_id))[1],
         null::text, null::text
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
           t.agent_service, f.conv, f.has_user),
g as (select bool_or(c.is_tool) as tool, bool_or(c.status = 'error') as errored
      from calls c group by c.trace_id, c.turn_span, c.lkey),
failed as (
  select c.trace_id, t.ref_span, t.trace_turn, t.started_at,
         (array_agg(c.name order by (c.name = 'unknown'), c.is_tool desc, (c.side = 'server') desc, c.id))[1] as tool
  from calls c join tstat t on t.trace_id = c.trace_id and t.turn_span is not distinct from c.turn_span
  group by c.trace_id, c.turn_span, t.ref_span, t.trace_turn, t.started_at, c.lkey
  having bool_or(c.is_tool and c.status = 'error'))
select 'turns'::text as k, count(*)::bigint as n, null::text as agent, null::text as agent_name, null::text as agent_service,
       null::text as tool, null::text as trace_id, null::text as span, null::boolean as trace_turn
from turns
union all
select 'tool_calls', count(*), null::text, null::text, null::text, null::text, null::text, null::text, null::boolean
from g where tool
union all
select 'other_calls', count(*), null::text, null::text, null::text, null::text, null::text, null::text, null::boolean
from g where not tool
union all
select 'failed_other', count(*), null::text, null::text, null::text, null::text, null::text, null::text, null::boolean
from g where errored and not tool
union all
select 'no_retrieval', count(*), t.agent, min(t.agent_name), min(t.agent_service), null::text, null::text, null::text, null::boolean
from tstat t where (not t.has_retrieval and not t.has_unlinked
  and (not t.trace_turn or t.has_client)
  and (t.agent is null or t.agent in (select r.agent from tstat r where r.has_retrieval and r.agent is not null))) and not t.has_action group by t.agent
union all
select 'failed_tool', count(*), null::text, null::text, null::text, f.tool,
       (array_agg(f.trace_id order by f.started_at desc nulls last, f.trace_id))[1],
       (array_agg(f.ref_span order by f.started_at desc nulls last, f.trace_id))[1],
       (array_agg(f.trace_turn order by f.started_at desc nulls last, f.trace_id))[1]
from failed f group by f.tool;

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
  select s.id, s.trace_id, s.span_id, s.parent_span_id, s.turn_kind, s.agent_name, s.agent_key, s.service_name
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
select coalesce(c.agent_name, c.agent_key)::text as id, coalesce(min(c.service_name), '')::text as service_name, (count(c.service_name) = 0)::boolean as no_service,
       coalesce(min(c.agent_name), '')::text as name, (count(c.agent_name) = 0)::boolean as no_name
from cand c
where not exists (select 1 from sub_roots r where r.id = c.id)
group by 1
order by 1
limit 500;
