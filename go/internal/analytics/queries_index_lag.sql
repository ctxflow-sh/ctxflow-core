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
-- `write`: first write of each index, pipeline run, source, hash and label, with its first ledger position (ties at one instant). `index`: first write of each index, of any
-- source. `source`: the sources parsed in the range.
--
-- A write is an upsert that did not fail and can be attributed to a source: it names one, or it names none and has
-- chunk ids that an ingest.chunk span declared.
--
-- Attribution, the rule of ID stability: source, hash and label are the upsert's; a field it lacks comes from the
-- latest chunk span that declared the chunk id at or before the write (of the same source when the upsert names one).
-- A chunk span declares from a millisecond before its end, never before its start: a client may take starts in whole
-- milliseconds and add finer durations, so the write that followed it can seem to end first.
-- An upsert that names its source writes one version of it, so it takes them from one declaration: the one of its
-- first chunk id that has any. One that names none may mix sources: each chunk is attributed on its own.
--
-- The plan must hold for an environment the statistics do not know yet (every estimate is one row, and a nested loop
-- then reads the whole environment once per row). So span is read once, the latest version of a span comes from a
-- window over that read, every join is a set join and the statement runs with nested loops off. The latest version is
-- the latest among the upsert and chunk spans: a resend that turned one into another kind of span leaves it standing.
--
-- Only the sources written or parsed in the range can give a change or a pending version, so only their chunks are
-- read. The exception: an upsert that names no source has none until its chunks are read. When the range has one,
-- every source is kept. When one exists only before the range, its chunks may belong to any source (and not to the
-- wanted one that declared the id earlier), so the declarations of all sources are read, but no other upsert.
with history as materialized (
  select h.* from (
    select sp.id, sp.seq, sp.step_kind, sp.status, sp.received_at,
           max(sp.seq) over (partition by sp.trace_id, sp.span_id) as last_seq,
           coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name,
           case when sp.step_kind = 'chunk'
                then coalesce(greatest(sp.ended_at - interval '1 millisecond', sp.started_at), sp.received_at)
                else coalesce(sp.ended_at, sp.started_at, sp.received_at) end as at,
           coalesce('run:' || sp.pipeline_ref, 'trace:' || sp.trace_id) as run_ref,
           coalesce(sp.step_source_id, '') as source_id, coalesce(sp.step_version_hash, '') as version_hash,
           coalesce(sp.step_version_label, '') as version_label
    from span sp
    where sp.tenant_id = @tenant_id and sp.project_id = @project_id and sp.environment_id = @environment_id
      and sp.step_kind in ('upsert', 'chunk') and sp.received_at >= @floor_at::timestamptz) h
  -- A chunk span that names no source declares nothing.
  where h.seq = h.last_seq and h.status <> 'error' and (h.step_kind = 'upsert' or h.source_id <> '')),
upserts as materialized (
  select h.id, h.seq, h.index_name, h.at, h.run_ref, h.source_id, h.version_hash, h.version_label,
         h.received_at >= @from_at::timestamptz and h.at >= @from_at::timestamptz as in_range
  from history h
  where h.step_kind = 'upsert' and h.at < @to_at::timestamptz),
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
-- The upserts whose writes are attributed: of those sources, or naming none. An upsert of the range that names no
-- source may belong to a source nothing else names, so then every source is kept.
narrowed as materialized (
  select u.* from upserts u
  where u.source_id = '' or u.source_id in (select w.source_id from wanted w)
     or exists (select 1 from upserts n where n.in_range and n.source_id = '')),
-- The spans whose chunks say something: the upserts that lack a field (or name no source) and the declarations.
spans as (
  select true as is_write, u.id, u.seq, u.at, u.source_id, u.version_hash, u.version_label, u.index_name, u.run_ref
  from narrowed u
  where u.source_id = '' or u.version_hash = '' or u.version_label = ''
  union all
  select false, h.id, h.seq, h.at, h.source_id, h.version_hash, h.version_label, '', ''
  from history h
  where h.step_kind = 'chunk'
    and (h.source_id in (select w.source_id from wanted w)
      or exists (select 1 from upserts n where n.source_id = ''))),
-- The one read of their chunks.
chunked as materialized (
  select s.*, c.chunk_id, c.position
  from spans s
  join span_chunk c on c.span_id = s.id
    and c.tenant_id = @tenant_id and c.project_id = @project_id and c.environment_id = @environment_id),
-- Writes and declarations in time order per chunk id: writes that name a source only meet the declarations of it,
-- the others those of any source. Never one join of each write with each declaration.
timeline as (
  select c.*, c.source_id as matching from chunked c
  union all
  select c.*, '' from chunked c
  where not c.is_write and exists (select 1 from upserts n where n.source_id = '')),
grouped as (
  select t.*, count(*) filter (where not t.is_write)
           over (partition by t.chunk_id collate "C", t.matching order by t.at, t.is_write, t.seq) as declaration
  from timeline t),
filled as materialized (
  select g.is_write, g.id, g.seq, g.position, g.at, g.index_name, g.run_ref, g.declaration, g.matching,
         coalesce(max(g.source_id) filter (where not g.is_write) over one, '') as source_id,
         coalesce(nullif(g.version_hash, ''), max(g.version_hash) filter (where not g.is_write) over one, '') as version_hash,
         coalesce(nullif(g.version_label, ''), max(g.version_label) filter (where not g.is_write) over one, '') as version_label
  from grouped g
  window one as (partition by g.chunk_id collate "C", g.matching, g.declaration)),
-- The declaration of each upsert that names its source: the one of its first chunk that has any.
own as (
  select distinct on (f.id) f.id, f.version_hash, f.version_label
  from filled f
  where f.is_write and f.matching <> '' and f.declaration > 0
  order by f.id, f.position),
writes as (
  select u.index_name, u.run_ref, u.source_id, coalesce(nullif(u.version_hash, ''), o.version_hash, '') as version_hash,
         coalesce(nullif(u.version_label, ''), o.version_label, '') as version_label, u.at, u.seq
  from narrowed u
  left join own o on o.id = u.id
  where u.source_id <> ''
  union all
  select f.index_name, f.run_ref, f.source_id, f.version_hash, f.version_label, f.at, f.seq
  from filled f
  where f.is_write and f.matching = '' and f.source_id <> '')
select 'write'::text as kind, w.index_name::text as index_name, w.run_ref::text as run_ref, w.source_id::text as source_id,
       w.version_hash::text as version_hash, w.version_label::text as version_label, min(w.at)::timestamptz as written_at,
       min(w.seq)::bigint as seq
from writes w
group by w.index_name, w.run_ref, w.source_id, w.version_hash, w.version_label
union all
-- The first upsert of each index that names a source or has chunk ids.
select 'index', u.index_name::text, '', '', '', '', min(u.at)::timestamptz, 0
from upserts u
where u.source_id <> '' or u.id in (select c.id from chunked c where c.is_write)
group by u.index_name
union all
select 'source', '', '', p.source_id::text, '', '', 'epoch'::timestamptz, 0
from parsed p;

-- name: SourceParses :many
-- The parses of the given sources within retention and before to_at, one row per pipeline (named as
-- the index it writes), version and declared change time with its first and last read (the start of the parse, else its receipt) and its first ledger position. Latest span version (among the parses: one read and a
-- window, no join), parses that did not fail.
select h.source_id::text as source_id, h.version_hash::text as version_hash, h.version_label::text as version_label,
       h.index_name::text as index_name, h.modified_at, min(h.read_at)::timestamptz as read_at, max(h.read_at)::timestamptz as last_read_at,
       min(h.seq)::bigint as seq
from (
  select coalesce(sp.step_source_id, '') as source_id, coalesce(sp.step_version_hash, '') as version_hash,
         coalesce(sp.step_version_label, '') as version_label, sp.step_source_modified_at as modified_at,
         coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name,
         coalesce(sp.started_at, sp.received_at) as read_at, sp.status, sp.seq,
         max(sp.seq) over (partition by sp.trace_id, sp.span_id) as last_seq
  from span sp
  where sp.tenant_id = @tenant_id and sp.project_id = @project_id and sp.environment_id = @environment_id
    and sp.step_kind = 'parse' and sp.received_at >= @floor_at::timestamptz) h
where h.seq = h.last_seq and h.status <> 'error' and h.source_id = any(@source_ids::text[])
  and (h.version_hash <> '' or h.version_label <> '') and h.read_at < @to_at::timestamptz
group by h.source_id, h.version_hash, h.version_label, h.index_name, h.modified_at;
