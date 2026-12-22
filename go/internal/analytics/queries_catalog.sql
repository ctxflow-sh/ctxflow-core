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
-- 20 versions of each row of the page. A chunk counts once per turn however many calls returned it.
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
    and d.environment_id = e.id and d.kind = 'chunk' and not d.dropped and d.id <= coalesce(sqlc.narg('as_of')::bigint, 9223372036854775807)),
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
-- For the chunks `item_refs` of one page of CatalogChunks: in how many turns at least one selection step declared that it
-- received the chunk and did not pass it on (a dropped row of span_document; a failed step writes none), and the name of
-- the step that did it in most turns, ties by name. A turn is what `retrieved` counts one by (the trace of an
-- environment), so a step counts once per turn however many calls or copies of a span it has; the latest version of a
-- span decides. The same environments, window and retention floor as the page, on the time the step was received. A
-- dropped row that declares another document than `source` is not counted; one that declares none is, because a step is
-- not bound to send the metadata of what it received. Narrow first: span_document_item_idx gives the rows of the chunks.
with envs as (
  select e.id,
    coalesce(sqlc.narg('env_floor')::timestamptz,
      case when e.ledger_retention_days is null then 'epoch'::timestamptz
      else date_trunc('day', now() at time zone 'UTC' - make_interval(days => e.ledger_retention_days)) at time zone 'UTC' end) as floor_at
  from environment e
  where e.tenant_id = @tenant_id and e.project_id = @project_id
    and (e.id = sqlc.narg('environment_id')::text or (sqlc.narg('environment_id')::text is null and e.deleted_at is null))),
hits as materialized (
  select d.item_ref, coalesce(nullif(s.selection_name, ''), nullif(s.tool_name, ''), s.name) as step,
    s.environment_id, s.trace_id
  from envs e
  join span_document d on d.tenant_id = @tenant_id and d.project_id = @project_id and d.environment_id = e.id
    and d.item_ref = any(@item_refs::text[]) and d.dropped and d.kind = 'chunk'
    and coalesce(d.declared ->> 'ctxflow.source_id', '') in ('', @source::text)
  join span s on s.id = d.span_id and s.tenant_id = @tenant_id and s.project_id = @project_id and s.environment_id = e.id
    and s.tool_kind in ('rerank', 'select') and s.received_at >= e.floor_at
    and s.received_at >= coalesce(sqlc.narg('from_at')::timestamptz, '-infinity') and s.received_at < coalesce(sqlc.narg('to_at')::timestamptz, 'infinity')
  where not exists (
    select 1 from span v
    where v.tenant_id = @tenant_id and v.project_id = @project_id and v.environment_id = e.id
      and v.trace_id = s.trace_id and v.span_id = s.span_id and v.seq > s.seq)),
by_step as (
  select item_ref, step, count(distinct (environment_id, trace_id)) as turns from hits group by 1, 2),
mostly as (
  select distinct on (item_ref) item_ref, step from by_step order by item_ref, turns desc, step),
total as (
  select item_ref, count(distinct (environment_id, trace_id)) as turns from hits group by 1)
select t.item_ref::text as item_ref, t.turns::int as filtered_out, m.step::text as filtered_mostly_by
from total t join mostly m using (item_ref);
