-- Queries of the load reader: the app calls of the window, that is every HTTP, database and MCP call, inside and outside
-- agent turns and pipeline steps.

-- name: AppCallFigures :many
-- Calls and latency over the whole window, per UTC day and per protocol (`by_day`, `by_protocol`). One call is the
-- latest version of its span. Not counted: an incoming HTTP request (an HTTP server span); the server half of an MCP
-- client/server pair (a server span whose client span was received: an MCP one of its trace with the same pair id, or
-- its parent); an HTTP span under a model call, a client tool call to a named server or an MCP client call, which is
-- their transport; an MCP protocol message; a call that is itself a tool call. The parents are looked for in
-- [near_from, near_to), wider than the window, so a parent received just outside it still counts. The day is the one the
-- call starts, or with no start the one it was received; a day outside [bucket_from, bucket_last] is empty. `clients`
-- are the MCP client calls; `carriers` are the spans an HTTP call below them is the transport of.
with near as materialized (
  select s.seq, s.trace_id, s.span_id, s.parent_span_id, s.app_protocol, s.app_side, s.app_protocol_call, s.pair_id,
         s.tool_name, s.tool_kind, s.started_at, s.ended_at, s.received_at
  from span s
  where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
    and s.received_at >= @near_from::timestamptz and s.received_at < @near_to::timestamptz
    and s.app_protocol in ('http', 'db', 'mcp')),
latest as materialized (
  select distinct on (n.trace_id, n.span_id) n.*
  from near n
  where n.received_at >= @from_at::timestamptz and n.received_at < @to_at::timestamptz
  order by n.trace_id, n.span_id, n.seq desc),
clients as materialized (
  select n.trace_id, n.span_id, n.pair_id from near n where n.app_protocol = 'mcp' and n.app_side = 'client'),
carriers as materialized (
  select s.trace_id, s.span_id from span s
  where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = @environment_id
    and s.received_at >= @near_from::timestamptz and s.received_at < @near_to::timestamptz
    and (s.turn_kind = 'agent' or s.llm_operation is not null or s.tool_name is not null or s.tool_kind is not null)
    and (s.llm_operation is not null or (s.tool_side = 'client' and s.tool_server is not null))
  union all
  select c.trace_id, c.span_id from clients c),
app_calls as (
  select l.app_protocol as protocol,
         case when coalesce(l.started_at, l.received_at) between @bucket_from::timestamptz and @bucket_last::timestamptz
              then to_char(coalesce(l.started_at, l.received_at) at time zone 'UTC', 'YYYY-MM-DD') end as day,
         case when l.ended_at >= l.started_at then extract(epoch from l.ended_at - l.started_at) * 1000 end::float8 as ms
  from latest l
  where l.app_protocol_call is not true
    -- A tool call: a tool, or a retrieval that names a tool.
    and not ((l.tool_name is not null or l.tool_kind is not null)
      and (coalesce(l.tool_kind, 'tool') = 'tool'
        or (l.tool_kind = 'retrieval' and l.tool_name is not null and l.tool_name <> 'retrieval')))
    and not (l.app_protocol = 'http' and l.app_side is not distinct from 'server')
    and not exists (select 1 from clients c where c.trace_id = l.trace_id and c.pair_id = l.pair_id
      and l.app_side = 'server')
    and not exists (select 1 from clients c where c.trace_id = l.trace_id and c.span_id = l.parent_span_id
      and l.app_protocol = 'mcp' and l.app_side = 'server')
    and not exists (select 1 from carriers c where c.trace_id = l.trace_id and c.span_id = l.parent_span_id
      and l.app_protocol = 'http'))
select (grouping(a.protocol) = 0)::boolean as by_protocol, (grouping(a.day) = 0)::boolean as by_day,
       coalesce(a.protocol, '')::text as protocol, coalesce(a.day, '')::text as day,
       count(*)::bigint as calls, count(a.ms)::bigint as measured,
       coalesce(min(a.ms), 0)::float8 as min_ms, coalesce(avg(a.ms), 0)::float8 as avg_ms,
       coalesce(max(a.ms), 0)::float8 as max_ms,
       coalesce(percentile_cont(0.95) within group (order by a.ms), 0)::float8 as p95_ms,
       coalesce(percentile_cont(0.99) within group (order by a.ms), 0)::float8 as p99_ms
from app_calls a
group by grouping sets ((), (a.day), (a.protocol));
