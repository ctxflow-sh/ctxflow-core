-- Queries of the catalog readers: the documents the agents retrieved in a project and the chunks of one document.
-- The two statements share their text (the environments in scope, the retrieved chunks, the page and the versions of
-- the page); sqlc has no fragments, so each carries its own copy. They differ in the grouping key and in `source`.
-- Narrow first: the environments in scope, then their tool spans of the window by the partial index on received_at,
-- then the chunks those spans returned; the counters are computed over that set only. A span received before the
-- retention floor of its environment is hidden: the floor is the one of package db (env_floor, when one environment is
-- asked for) or, project-wide, the same rule over each environment's retention.

-- name: CatalogProjectVisible :one
-- True when the project (and the environment, when given) belongs to the tenant: the one 404 of the catalog reads.
select exists (
  select 1 from project p
  where p.tenant_id = @tenant_id and p.id = @project_id
    and (sqlc.narg('environment_id')::text is null or exists (
      select 1 from environment e
      where e.tenant_id = p.tenant_id and e.project_id = p.id and e.id = sqlc.narg('environment_id')::text)))::boolean as visible;

-- name: CatalogDocuments :many
-- One page of the documents (declared source_id; '' is the unknown source, sorted last) most retrieved first, keyset after
-- (after_count, after_key) when has_cursor, with the counters, the coverage of the whole consulted set and the latest
-- 20 versions of each row of the page. A chunk counts once per turn however many calls returned it. With `source`,
-- only the items of that document are read.
with envs as (
  select e.id,
    coalesce(sqlc.narg('env_floor')::timestamptz,
      case when e.ledger_retention_days is null then 'epoch'::timestamptz
      else date_trunc('day', now() at time zone 'UTC' - make_interval(days => e.ledger_retention_days)) at time zone 'UTC' end) as floor_at
  from environment e
  where e.tenant_id = @tenant_id and e.project_id = @project_id
    and (e.id = sqlc.narg('environment_id')::text or (sqlc.narg('environment_id')::text is null and e.deleted_at is null))),
ci as materialized (
  select s.environment_id, s.trace_id as turn_id, d.id as document_id, d.item_ref,
    coalesce(nullif(d.declared ->> 'ctxflow.source_id', ''), '') as source_key,
    nullif(d.declared ->> 'ctxflow.source_version', '') as source_version,
    coalesce(s.started_at, s.received_at) as retrieved_at
  from envs e
  join span s on s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = e.id
    and s.tool_kind is not null and s.received_at >= e.floor_at
    and s.received_at >= coalesce(sqlc.narg('from_at')::timestamptz, '-infinity') and s.received_at < coalesce(sqlc.narg('to_at')::timestamptz, 'infinity')
  join span_document d on d.span_id = s.id and d.tenant_id = @tenant_id and d.project_id = @project_id
    and d.environment_id = e.id and d.kind = 'chunk' and not d.dropped and d.id <= coalesce(sqlc.narg('as_of')::bigint, 9223372036854775807)
  where sqlc.narg('source')::text is null or d.declared ->> 'ctxflow.source_id' = sqlc.narg('source')::text),
pg as (
  select source_key, max(retrieved_at) as last_retrieved_at, max(document_id) as as_of from ci group by source_key),
pr as (
  select source_key, count(*)::int as retrieved from (select distinct source_key, environment_id, turn_id, item_ref from ci) x group by source_key),
pc as (
  select source_key, count(item_ref)::int as chunks from (select distinct source_key, item_ref from ci) x group by source_key),
pt as (
  select source_key, count(turn_id)::int as turns from (select distinct source_key, turn_id from ci) x group by source_key),
g as (
  select pg.source_key, md5(pg.source_key) as key_hash, coalesce(pc.chunks, 0) as chunks, pr.retrieved, coalesce(pt.turns, 0) as turns,
    pg.last_retrieved_at, max(pg.as_of) over () as as_of,
    (sum(pr.retrieved) over ())::int as cov_retrieved,
    coalesce(sum(pr.retrieved) filter (where pg.source_key = '') over (), 0)::int as cov_without_source
  from pg join pr using (source_key) left join pc using (source_key) left join pt using (source_key)),
p as (
  select * from g
  where (not @has_cursor::boolean) or source_key = ''
    or retrieved < @after_count::bigint or (retrieved = @after_count::bigint and key_hash > @after_key::text)
  order by (source_key = ''), retrieved desc, key_hash
  limit @row_limit::bigint),
vs as materialized (
  select source_key as sk, source_version as sv, max(retrieved_at) as last_at
  from ci
  where source_version is not null and source_key = any(array(select source_key from p))
  group by 1, 2)
select p.source_key::text as source_key, p.key_hash::text as key_hash, p.chunks::int as chunks, p.retrieved::int as retrieved,
  p.turns::int as turns, p.last_retrieved_at::timestamptz as last_retrieved_at, p.as_of::bigint as as_of,
  p.cov_retrieved::int as cov_retrieved, p.cov_without_source::int as cov_without_source,
  v.versions::text[] as versions, v.versions_count::int as versions_count
from p
cross join lateral (
  select coalesce((array_agg(sv order by last_at desc, sv))[1:20], '{}') as versions, count(*)::int as versions_count
  from vs where vs.sk = p.source_key) v
order by (p.source_key = ''), p.retrieved desc, p.key_hash;

-- name: CatalogChunks :many
-- One page of the chunks (item_ref) of the document `source` ('' is the unknown source), most retrieved first, keyset
-- after (after_count, after_key) when has_cursor, with the counters and the latest 20 versions of each row of the page.
with envs as (
  select e.id,
    coalesce(sqlc.narg('env_floor')::timestamptz,
      case when e.ledger_retention_days is null then 'epoch'::timestamptz
      else date_trunc('day', now() at time zone 'UTC' - make_interval(days => e.ledger_retention_days)) at time zone 'UTC' end) as floor_at
  from environment e
  where e.tenant_id = @tenant_id and e.project_id = @project_id
    and (e.id = sqlc.narg('environment_id')::text or (sqlc.narg('environment_id')::text is null and e.deleted_at is null))),
ci as materialized (
  select s.environment_id, s.trace_id as turn_id, d.id as document_id, d.kind, d.item_ref,
    nullif(d.declared ->> 'ctxflow.source_version', '') as source_version, md5(d.item_ref) as key_hash,
    coalesce(s.started_at, s.received_at) as retrieved_at,
    (d.id = min(d.id) over (partition by s.environment_id, s.trace_id, d.item_ref,
      nullif(d.declared ->> 'ctxflow.source_id', ''))) as first_in_turn
  from envs e
  join span s on s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = e.id
    and s.tool_kind is not null and s.received_at >= e.floor_at
    and s.received_at >= coalesce(sqlc.narg('from_at')::timestamptz, '-infinity') and s.received_at < coalesce(sqlc.narg('to_at')::timestamptz, 'infinity')
  join span_document d on d.span_id = s.id and d.tenant_id = @tenant_id and d.project_id = @project_id
    and d.environment_id = e.id and d.kind = 'chunk' and not d.dropped and d.id <= coalesce(sqlc.narg('as_of')::bigint, 9223372036854775807)
    and coalesce(nullif(d.declared ->> 'ctxflow.source_id', ''), '') = @source::text),
g as (
  select item_ref, min(kind) as kind, md5(item_ref) as key_hash,
    (count(*) filter (where first_in_turn))::int as retrieved,
    count(distinct turn_id)::int as turns,
    max(retrieved_at) as last_retrieved_at,
    max(max(document_id)) over () as as_of
  from ci
  group by item_ref),
p as (
  select * from g
  where (not @has_cursor::boolean)
    or retrieved < @after_count::bigint or (retrieved = @after_count::bigint and key_hash > @after_key::text)
  order by retrieved desc, key_hash
  limit @row_limit::bigint),
vs as materialized (
  select key_hash as kh, source_version as sv, max(retrieved_at) as last_at
  from ci
  where source_version is not null and key_hash = any(array(select key_hash from p))
  group by 1, 2)
select p.item_ref::text as item_ref, p.kind::text as kind, p.key_hash::text as key_hash, p.retrieved::int as retrieved,
  p.turns::int as turns, p.last_retrieved_at::timestamptz as last_retrieved_at, p.as_of::bigint as as_of,
  v.versions::text[] as versions, v.versions_count::int as versions_count
from p
cross join lateral (
  select coalesce((array_agg(sv order by last_at desc, sv))[1:20], '{}') as versions, count(*)::int as versions_count
  from vs where vs.kh = p.key_hash) v
order by p.retrieved desc, p.key_hash;

-- name: CatalogFiltered :many
-- For the chunks `item_refs` of one page of CatalogChunks: of the turns each one counts in `retrieved` (the same
-- document `source`, environments, window, retention floor and `as_of`), in how many at least one selection step
-- declared that it received the chunk and did not pass it on, and the name of the step that did it in most of them,
-- ties by name. A turn is the trace of an environment, as in `retrieved`. Never more than `retrieved`.
-- The document is the one the turn retrieved the chunk from. A discard that declares another document the turn also
-- retrieved the chunk from counts for that one only; one that declares none, or one the turn did not retrieve it from,
-- counts for every document the turn retrieved it from. The steps of a turn count whenever they were received.
-- A step's items match as in the turn view (rules_delivery.go): an item known only by the hash of its text is the first
-- item of the turn with that hash and an id (a failed step gives none), and a step leaves out what none of its own rows
-- passed on.
-- Narrow first: the rows of the page's chunks (span_document_item_idx), then the spans of the turns they are in. The
-- matching inside a turn is done with window functions over one set: the planner cannot size these sets, and a join
-- between them becomes a nested loop over all of them.
with envs as (
  select e.id,
    coalesce(sqlc.narg('env_floor')::timestamptz,
      case when e.ledger_retention_days is null then 'epoch'::timestamptz
      else date_trunc('day', now() at time zone 'UTC' - make_interval(days => e.ledger_retention_days)) at time zone 'UTC' end) as floor_at
  from environment e
  where e.tenant_id = @tenant_id and e.project_id = @project_id
    and (e.id = sqlc.narg('environment_id')::text or (sqlc.narg('environment_id')::text is null and e.deleted_at is null))),
ret as materialized (
  select s.environment_id, s.trace_id, e.floor_at, d.item_ref, d.text_hash, coalesce(d.declared ->> 'ctxflow.source_id', '') as source
  from envs e
  join span_document d on d.tenant_id = @tenant_id and d.project_id = @project_id and d.environment_id = e.id
    and d.item_ref = any(@item_refs::text[]) and d.kind = 'chunk' and not d.dropped
    and d.id <= coalesce(sqlc.narg('as_of')::bigint, 9223372036854775807)
  join span s on s.id = d.span_id and s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = e.id
    and s.tool_kind is not null and s.received_at >= e.floor_at
    and s.received_at >= coalesce(sqlc.narg('from_at')::timestamptz, '-infinity') and s.received_at < coalesce(sqlc.narg('to_at')::timestamptz, 'infinity')),
calls as materialized (
  select c.id, t.environment_id, t.trace_id, c.span_id, c.tool_kind, c.step, c.at, c.failed,
    bool_or(coalesce(c.tool_kind in ('rerank', 'select'), false)) over (partition by t.environment_id, t.trace_id) as stepped
  from (select distinct environment_id, trace_id, floor_at from ret where source = @source::text) t
  cross join lateral (
    select distinct on (s.span_id) s.id, s.span_id, s.tool_kind, coalesce(s.started_at, s.ended_at) as at,
      coalesce(s.tool_status, s.status) = 'error' as failed,
      coalesce(nullif(s.selection_name, ''), nullif(s.tool_name, ''), s.name) as step
    from span s
    where s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = t.environment_id
      and s.trace_id = t.trace_id and s.received_at >= t.floor_at
    order by s.span_id, s.seq desc nulls last) c
  where c.tool_kind is not null),
items as materialized (
  select c.environment_id, c.trace_id, c.id as call_id, c.span_id, c.at, c.step,
    coalesce(c.tool_kind in ('rerank', 'select'), false) as is_step,
    coalesce(c.tool_kind in ('rerank', 'select') and c.failed, false) as failed_step, d.rank, d.item_ref, d.text_hash, d.dropped,
    coalesce(d.declared ->> 'ctxflow.source_id', '') as source
  from calls c
  join span_document d on d.span_id = c.id and d.tenant_id = @tenant_id and d.project_id = @project_id
    and d.environment_id = c.environment_id and d.kind = 'chunk'
  where c.stepped),
facts as (
  select environment_id, trace_id, call_id, span_id, at, rank, step, is_step, item_ref, text_hash, dropped, source,
    false as retrieval, failed_step or item_ref = 'hash:' || text_hash as no_id
  from items
  union all
  select environment_id, trace_id, null, null, null, null, null, false, item_ref, text_hash, false, source, true, true from ret),
named as (
  select f.*,
    case when f.item_ref = 'hash:' || f.text_hash
      then coalesce(first_value(case when not f.no_id then f.item_ref end) over (partition by f.environment_id, f.trace_id, f.text_hash
        order by f.no_id, f.at, f.span_id, f.rank), f.item_ref)
      else f.item_ref end as ref
  from facts f),
marked as (
  select n.environment_id, n.trace_id, n.ref, n.step, n.source,
    n.is_step and bool_and(n.dropped) over (partition by n.call_id, n.ref) as left_out,
    array_agg(n.source) filter (where n.retrieval) over turn_item as sources,
    array_agg(n.item_ref) filter (where n.retrieval and n.source = @source::text) over turn_item as chunks
  from named n
  window turn_item as (partition by n.environment_id, n.trace_id, n.ref)),
hits as materialized (
  select c.item_ref, m.step, m.environment_id, m.trace_id
  from marked m
  cross join lateral unnest(m.chunks) c(item_ref)
  where m.left_out and (m.source in ('', @source::text) or m.source <> all(m.sources))),
by_step as (
  select item_ref, step, count(distinct (environment_id, trace_id)) as turns from hits group by 1, 2),
mostly as (
  select distinct on (item_ref) item_ref, step from by_step order by item_ref, turns desc, step),
total as (
  select item_ref, count(distinct (environment_id, trace_id)) as turns from hits group by 1)
select t.item_ref::text as item_ref, t.turns::int as filtered_out, m.step::text as filtered_mostly_by
from total t join mostly m using (item_ref);
