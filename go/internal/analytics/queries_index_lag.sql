-- Queries of the index lag. Every statement pins the chain key and the retention floor (`floor_at`).

-- name: HasNamedUpsert :one
-- Whether an upsert that names its source was ever received (inside the retention floor): it is an index write even
-- without chunk ids.
select exists (select 1 from span sp
               where sp.tenant_id = @tenant_id and sp.project_id = @project_id and sp.environment_id = @environment_id
                 and sp.step_kind = 'upsert' and sp.status <> 'error' and sp.step_source_id <> ''
                 and sp.received_at >= @floor_at::timestamptz)::boolean as found;

-- name: IndexLagHistory :many
-- What the lag of the range [from_at, to_at) needs from the writes before to_at, within retention. Rows of kind
-- `write`: first write of each index, pipeline run, source, hash and label. `index`: first write of each index, of any
-- source. `source`: the sources parsed in the range.
--
-- A write is an upsert that did not fail and can be attributed to a source: it names one, or it names none and has
-- chunk ids that an ingest.chunk span declared.
--
-- An upsert that names its source writes one version of it, so it needs one declaration and not one per chunk: its
-- chunk ids are looked up in order until a chunk span of that same source declared one (at or before the write), and
-- only when the upsert lacks the hash or the label.
--
-- An upsert that names no source may mix sources: each of its chunks takes source, hash and label from the latest
-- chunk span that declared the id at or before the write. Writes and declarations are never joined to each other:
-- they are merged in time order per chunk id, so the cost grows with their number, not with its square.
--
-- The plan must hold for an environment the statistics do not know yet (every estimate is one row): the latest-version
-- check compares `l.seq + 0` so that only the identity of the span picks its index, and the chunks of one upsert are
-- read by span id alone, in position order.
--
-- Only the sources written or parsed in the range can give a change or a pending version, so only their history is
-- read. The exception: an upsert that names no source has none until its chunks are read, so all of those are.
with upserts as materialized (
  select sp.id, sp.seq, sp.trace_id, sp.span_id, coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name,
         coalesce(sp.ended_at, sp.started_at, sp.received_at) as at,
         coalesce('run:' || sp.pipeline_ref, 'trace:' || sp.trace_id) as run_ref,
         coalesce(sp.step_source_id, '') as source_id, coalesce(sp.step_version_hash, '') as version_hash,
         coalesce(sp.step_version_label, '') as version_label,
         sp.received_at >= @from_at::timestamptz
           and coalesce(sp.ended_at, sp.started_at, sp.received_at) >= @from_at::timestamptz as in_range
  from span sp
  where sp.tenant_id = @tenant_id and sp.project_id = @project_id and sp.environment_id = @environment_id
    and sp.step_kind = 'upsert' and sp.status <> 'error' and sp.received_at >= @floor_at::timestamptz
    and coalesce(sp.ended_at, sp.started_at, sp.received_at) < @to_at::timestamptz),
parsed as materialized (
  select distinct p.step_source_id as source_id
  from span p
  where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id
    and p.step_kind = 'parse' and p.status <> 'error' and p.step_source_id <> '' and p.received_at >= @from_at::timestamptz
    and coalesce(p.started_at, p.received_at) >= @from_at::timestamptz
    and coalesce(p.started_at, p.received_at) < @to_at::timestamptz),
wanted as materialized (
  select u.source_id from upserts u where u.in_range and u.source_id <> ''
  union
  select p.source_id from parsed p),
-- The latest version of the upserts of those sources and of the ones that name none. An upsert of the range that names
-- no source may belong to a source nothing else names, so then every source is kept.
latest as materialized (
  select u.* from upserts u
  where (u.source_id = '' or u.source_id in (select w.source_id from wanted w)
      or exists (select 1 from upserts n where n.in_range and n.source_id = ''))
    and not exists (select 1 from span l where l.tenant_id = @tenant_id and l.project_id = @project_id
      and l.environment_id = @environment_id and l.trace_id = u.trace_id and l.span_id = u.span_id and l.seq + 0 > u.seq)),
-- One row per chunk of the upserts that name no source.
nameless as materialized (
  select u.seq, u.index_name, u.at, u.run_ref, u.version_hash, u.version_label, c.chunk_id
  from latest u
  join span_chunk c on c.span_id = u.id
    and c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id
  where u.source_id = ''),
declared as materialized (
  select d.seq, c.chunk_id, coalesce(d.ended_at, d.started_at, d.received_at) as at,
         d.step_source_id as source_id, coalesce(d.step_version_hash, '') as version_hash,
         coalesce(d.step_version_label, '') as version_label
  from (select distinct n.chunk_id from nameless n) i
  join span_chunk c on c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id
    and c.chunk_id = i.chunk_id
  join span d on d.id = c.span_id
  where d.step_kind = 'chunk' and d.status <> 'error' and d.step_source_id <> '' and d.received_at >= @floor_at::timestamptz
    and not exists (select 1 from span l where l.tenant_id = @tenant_id and l.project_id = @project_id
      and l.environment_id = @environment_id and l.trace_id = d.trace_id and l.span_id = d.span_id and l.seq + 0 > d.seq)),
timeline as (
  select false as is_write, d.chunk_id, d.at, d.seq, d.source_id, d.version_hash, d.version_label,
         ''::text as index_name, ''::text as run_ref
  from declared d
  union all
  select true, n.chunk_id, n.at, n.seq, '', n.version_hash, n.version_label, n.index_name, n.run_ref
  from nameless n),
grouped as (
  select t.*, count(*) filter (where not t.is_write)
           over (partition by t.chunk_id collate "C" order by t.at, t.is_write, t.seq) as declaration
  from timeline t),
filled as (
  select g.is_write, g.at, g.index_name, g.run_ref,
         coalesce(max(g.source_id) filter (where not g.is_write) over one, '') as source_id,
         coalesce(nullif(g.version_hash, ''), max(g.version_hash) filter (where not g.is_write) over one, '') as version_hash,
         coalesce(nullif(g.version_label, ''), max(g.version_label) filter (where not g.is_write) over one, '') as version_label
  from grouped g
  window one as (partition by g.chunk_id collate "C", g.declaration)),
writes as (
  select u.index_name, u.run_ref, u.source_id, u.version_hash, u.version_label, u.at
  from latest u
  where u.source_id <> '' and u.version_hash <> '' and u.version_label <> ''
  union all
  -- The upsert that lacks a field: one declaration of its source, found through its chunk ids in order.
  select u.index_name, u.run_ref, u.source_id, coalesce(nullif(u.version_hash, ''), x.version_hash, ''),
         coalesce(nullif(u.version_label, ''), x.version_label, ''), u.at
  from latest u
  left join lateral (
    select found.version_hash, found.version_label
    from (select own.chunk_id, own.position, own.tenant_id, own.project_id, own.environment_id
          from span_chunk own where own.span_id = u.id order by own.position offset 0) w
    cross join lateral (
      select d.step_version_hash as version_hash, d.step_version_label as version_label
      from span_chunk c
      join span d on d.id = c.span_id
      where c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id
        and c.chunk_id = w.chunk_id and d.step_kind = 'chunk' and d.status <> 'error'
        and d.step_source_id = u.source_id and d.received_at >= @floor_at::timestamptz
        and coalesce(d.ended_at, d.started_at, d.received_at) <= u.at
        and not exists (select 1 from span l where l.tenant_id = @tenant_id and l.project_id = @project_id
          and l.environment_id = @environment_id and l.trace_id = d.trace_id and l.span_id = d.span_id and l.seq + 0 > d.seq)
      order by coalesce(d.ended_at, d.started_at, d.received_at) desc, d.seq desc limit 1) found
    where w.tenant_id = @tenant_id and w.project_id = @project_id and w.environment_id = @environment_id
    order by w.position limit 1) x on true
  where u.source_id <> '' and (u.version_hash = '' or u.version_label = '')
  union all
  select f.index_name, f.run_ref, f.source_id, f.version_hash, f.version_label, f.at
  from filled f
  where f.is_write),
-- The first write of each index, of any source: the earliest upsert, by time, that is a latest version and can be
-- attributed. The fence keeps the checks lazy: they stop at the first upsert that passes.
index_first as (
  select i.index_name, first.at
  from (select distinct u.index_name from upserts u) i
  cross join lateral (
    select o.at from (select * from upserts u where u.index_name = i.index_name order by u.at offset 0) o
    where (o.source_id <> '' or exists (select 1 from span_chunk c where c.span_id = o.id
        and c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id))
      and not exists (select 1 from span l where l.tenant_id = @tenant_id and l.project_id = @project_id
        and l.environment_id = @environment_id and l.trace_id = o.trace_id and l.span_id = o.span_id and l.seq + 0 > o.seq)
    limit 1) first)
select 'write'::text as kind, w.index_name::text as index_name, w.run_ref::text as run_ref, w.source_id::text as source_id, w.version_hash::text as version_hash,
       w.version_label::text as version_label, min(w.at)::timestamptz as written_at
from writes w
where w.source_id <> ''
group by w.index_name, w.run_ref, w.source_id, w.version_hash, w.version_label
union all
select 'index', i.index_name, '', '', '', '', i.at::timestamptz
from index_first i
union all
select 'source', '', '', p.source_id::text, '', '', 'epoch'::timestamptz
from parsed p;

-- name: SourceParses :many
-- The parses of the given sources within retention and before to_at, one row per version and declared change time with
-- its first read (the start of the parse, else its receipt). Latest span version, parses that did not fail.
select sp.step_source_id::text as source_id, coalesce(sp.step_version_hash, '')::text as version_hash,
       coalesce(sp.step_version_label, '')::text as version_label, sp.step_source_modified_at as modified_at,
       min(coalesce(sp.started_at, sp.received_at))::timestamptz as read_at
from span sp
where sp.tenant_id = @tenant_id and sp.project_id = @project_id and sp.environment_id = @environment_id
  and sp.step_kind = 'parse' and sp.status <> 'error' and sp.received_at >= @floor_at::timestamptz
  and sp.step_source_id = any(@source_ids::text[])
  and (sp.step_version_hash <> '' or sp.step_version_label <> '')
  and coalesce(sp.started_at, sp.received_at) < @to_at::timestamptz
  and not exists (select 1 from span l where l.tenant_id = @tenant_id and l.project_id = @project_id
    and l.environment_id = @environment_id and l.trace_id = sp.trace_id and l.span_id = sp.span_id and l.seq > sp.seq)
group by sp.step_source_id, sp.step_version_hash, sp.step_version_label, sp.step_source_modified_at;
