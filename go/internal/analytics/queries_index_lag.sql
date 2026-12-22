-- Queries of the index lag. Every statement pins the chain key and the retention floor (`floor_at`).

-- name: IndexLagHistory :many
-- What the lag of the range [from_at, to_at) needs from the writes before to_at, within retention. Rows of kind
-- `write`: first write of each index, pipeline run, source, hash and label. `index`: first write of each index, of any
-- source. `source`: the sources parsed in the range.
--
-- Each field of a written chunk (source, hash, label) is the upsert's; a field it lacks comes from the latest
-- ingest.chunk span that declared the chunk id at or before the write, only of the same source when the upsert names
-- one. So chunks are looked up only for upserts that lack a field. Writes and declarations are never joined to each
-- other: they are merged in time order per chunk id, so the cost grows with their number, not with its square.
with upserts as materialized (
  select sp.id, sp.seq, coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name,
         coalesce(sp.ended_at, sp.started_at, sp.received_at) as at,
         coalesce('run:' || sp.pipeline_ref, 'trace:' || sp.trace_id) as run_ref,
         coalesce(sp.step_source_id, '') as source_id, coalesce(sp.step_version_hash, '') as version_hash,
         coalesce(sp.step_version_label, '') as version_label,
         sp.received_at >= @from_at::timestamptz
           and coalesce(sp.ended_at, sp.started_at, sp.received_at) >= @from_at::timestamptz as in_range
  from span sp
  where sp.tenant_id = @tenant_id and sp.project_id = @project_id and sp.environment_id = @environment_id
    and sp.step_kind = 'upsert' and sp.status <> 'error' and sp.received_at >= @floor_at::timestamptz
    and coalesce(sp.ended_at, sp.started_at, sp.received_at) < @to_at::timestamptz
    and not exists (select 1 from span l where l.tenant_id = @tenant_id and l.project_id = @project_id
      and l.environment_id = @environment_id and l.trace_id = sp.trace_id and l.span_id = sp.span_id and l.seq > sp.seq)),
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
-- The upserts of the sources that changed or were parsed. An upsert that names no source may belong to any of them,
-- and one in the range may belong to a source nothing else names.
narrowed as materialized (
  select u.* from upserts u
  where u.source_id = '' or u.source_id in (select w.source_id from wanted w)
     or exists (select 1 from upserts n where n.in_range and n.source_id = '')),
-- One row per chunk of the upserts that lack a field.
lacking as materialized (
  select u.seq, u.index_name, u.at, u.run_ref, u.source_id, u.version_hash, u.version_label, c.chunk_id
  from narrowed u
  join span_chunk c on c.span_id = u.id
    and c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id
  where u.source_id = '' or u.version_hash = '' or u.version_label = ''),
declared as materialized (
  select d.seq, c.chunk_id, coalesce(d.ended_at, d.started_at, d.received_at) as at,
         d.step_source_id as source_id, coalesce(d.step_version_hash, '') as version_hash,
         coalesce(d.step_version_label, '') as version_label
  from (select distinct l.chunk_id from lacking l) i
  join span_chunk c on c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id
    and c.chunk_id = i.chunk_id
  join span d on d.id = c.span_id
  where d.step_kind = 'chunk' and d.status <> 'error' and d.step_source_id <> '' and d.received_at >= @floor_at::timestamptz
    and not exists (select 1 from span l where l.tenant_id = @tenant_id and l.project_id = @project_id
      and l.environment_id = @environment_id and l.trace_id = d.trace_id and l.span_id = d.span_id and l.seq > d.seq)),
-- `matching` is the source a write takes declarations of: its own, or '' for any.
timeline as (
  select false as is_write, d.chunk_id, d.source_id as matching, d.at, d.seq, d.source_id, d.version_hash,
         d.version_label, ''::text as index_name, ''::text as run_ref
  from declared d
  union all
  select false, d.chunk_id, '', d.at, d.seq, d.source_id, d.version_hash, d.version_label, '', ''
  from declared d
  union all
  select true, l.chunk_id, l.source_id, l.at, l.seq, l.source_id, l.version_hash, l.version_label, l.index_name, l.run_ref
  from lacking l),
grouped as (
  select t.*, count(*) filter (where not t.is_write)
           over (partition by t.chunk_id collate "C", t.matching order by t.at, t.is_write, t.seq) as declaration
  from timeline t),
filled as (
  select g.is_write, g.at, g.index_name, g.run_ref,
         coalesce(nullif(g.source_id, ''), max(g.source_id) filter (where not g.is_write) over one, '') as source_id,
         coalesce(nullif(g.version_hash, ''), max(g.version_hash) filter (where not g.is_write) over one, '') as version_hash,
         coalesce(nullif(g.version_label, ''), max(g.version_label) filter (where not g.is_write) over one, '') as version_label
  from grouped g
  window one as (partition by g.chunk_id collate "C", g.matching, g.declaration)),
writes as (
  select f.index_name, f.run_ref, f.source_id, f.version_hash, f.version_label, f.at
  from filled f
  where f.is_write
  union all
  select u.index_name, u.run_ref, u.source_id, u.version_hash, u.version_label, u.at
  from narrowed u
  where u.source_id <> '' and u.version_hash <> '' and u.version_label <> ''
    and exists (select 1 from span_chunk c where c.span_id = u.id
      and c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id))
select 'write'::text as kind, w.index_name, w.run_ref, w.source_id::text as source_id, w.version_hash::text as version_hash,
       w.version_label::text as version_label, min(w.at)::timestamptz as written_at
from writes w
where w.source_id <> ''
group by w.index_name, w.run_ref, w.source_id, w.version_hash, w.version_label
union all
select 'index', u.index_name, '', '', '', '', min(u.at)::timestamptz
from upserts u
group by u.index_name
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
