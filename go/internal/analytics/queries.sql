-- name: ProbeSignals :one
-- One existence probe per way a signal can hold (agent turns to source reads), in the order of the arms: the signals of an environment
-- are computed at read time from span and its child tables. Each probe is narrowed by the chain key first.
SELECT
  EXISTS (SELECT 1 FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    AND (s.turn_kind = 'agent' OR s.llm_operation IS NOT NULL OR s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL) LIMIT 1) AS agent_turns,
  EXISTS (SELECT 1 FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    AND s.conversation_key IS NOT NULL LIMIT 1) AS identity_conversation,
  EXISTS (SELECT 1 FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    AND s.end_user_ref IS NOT NULL LIMIT 1) AS identity_user,
  EXISTS (SELECT 1 FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    AND s.tool_kind = 'tool' LIMIT 1) AS tools_tool,
  EXISTS (SELECT 1 FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    AND s.tool_kind = 'retrieval' AND s.tool_name <> 'retrieval' LIMIT 1) AS tools_retrieval,
  EXISTS (SELECT 1 FROM span_document d JOIN span s ON s.id = d.span_id AND s.received_at >= @received_floor
    WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id
    AND d.identified AND NOT d.dropped LIMIT 1) AS retrieval_ids,
  EXISTS (SELECT 1 FROM span_document d JOIN span s ON s.id = d.span_id AND s.received_at >= @received_floor
    WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id
    AND d.declared IS NOT NULL AND d.declared <> '{}'::jsonb AND NOT d.dropped LIMIT 1) AS item_metadata,
  EXISTS (SELECT 1 FROM span_document d JOIN span s ON s.id = d.span_id AND s.received_at >= @received_floor
    WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id
    AND d.content_hash IS NOT NULL AND NOT d.dropped LIMIT 1) AS item_hash,
  EXISTS (SELECT 1 FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    AND s.status <> 'error' AND s.step_kind = 'upsert'
    AND EXISTS (SELECT 1 FROM span_chunk c WHERE c.span_id = s.id AND c.chunk_id <> '') LIMIT 1) AS index_writes_upsert,
  EXISTS (SELECT 1 FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    AND s.status <> 'error' AND s.step_kind = 'delete'
    AND EXISTS (SELECT 1 FROM span_chunk c WHERE c.span_id = s.id AND c.chunk_id <> '') LIMIT 1) AS index_writes_delete,
  EXISTS (SELECT 1 FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    AND s.status <> 'error' AND s.step_kind = 'parse' AND s.step_source_id <> ''
    AND (s.step_version_label <> '' OR s.step_version_hash <> '') LIMIT 1) AS source_reads_parse,
  EXISTS (SELECT 1 FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    AND s.status <> 'error' AND s.step_kind = 'delete' AND s.step_source_id <> ''
    AND NOT EXISTS (SELECT 1 FROM span_chunk c WHERE c.span_id = s.id) LIMIT 1) AS source_reads_delete,
  EXISTS (SELECT 1 FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    AND s.status <> 'error' AND s.step_kind = 'data-write'
    AND EXISTS (SELECT 1 FROM span_artifact_ref r WHERE r.span_id = s.id
      AND r.artifact_kind = 'record' AND r.direction = 'output') LIMIT 1) AS source_reads_write;

-- name: PipelineWins :one
-- True when the environment has events of the pipeline (a chunk write or delete, or a source read): they win over
-- the observer's events.
SELECT (
  EXISTS (SELECT 1 FROM span_chunk c
    CROSS JOIN LATERAL (SELECT 1 FROM span sp WHERE sp.id = c.span_id AND sp.received_at >= @received_floor AND sp.step_kind IN ('upsert', 'delete') LIMIT 1) x
    WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id)
  OR EXISTS (SELECT 1 FROM span_artifact_ref r
    CROSS JOIN LATERAL (SELECT 1 FROM span sp WHERE sp.id = r.span_id AND sp.received_at >= @received_floor AND sp.step_kind = 'parse' LIMIT 1) x
    WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
      AND r.artifact_kind = 'document' AND r.direction = 'output')
)::boolean AS wins;

-- name: DocumentEventKinds :one
-- Whether the environment has document events (a source read or a document delete of an ingestion) and record events.
SELECT
  EXISTS (SELECT 1 FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    AND s.step_kind IN ('parse', 'delete') AND NULLIF(s.step_source_id, '') IS NOT NULL) AS has_document,
  EXISTS (SELECT 1 FROM span_artifact_ref r WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id
    AND r.environment_id = @environment_id AND r.artifact_kind = 'record') AS has_record;

-- name: ChunkCoverage :many
-- The live chunks at an instant per index, with those that declare both source_id and source_version (declared-source coverage).
with lw as materialized (select sp.id, sp.seq, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
        sp.ended_at, sp.started_at, sp.received_at, sp.step_source_id, sp.step_version_label,
        sp.step_version_hash, sp.step_id_mode, sp.step_chunker_version
      from span sp
      where sp.tenant_id = @tenant_id AND sp.project_id = @project_id AND sp.environment_id = @environment_id AND sp.received_at >= @received_floor and sp.step_kind in ('upsert', 'delete') and sp.status <> 'error' and coalesce(sp.ended_at, sp.started_at, sp.received_at) < @at::timestamptz and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)),
    lch as materialized (select sp.id, sp.seq, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
        sp.ended_at, sp.started_at, sp.received_at, sp.step_source_id, sp.step_version_label,
        sp.step_version_hash, sp.step_id_mode, sp.step_chunker_version
      from span sp
      where sp.tenant_id = @tenant_id AND sp.project_id = @project_id AND sp.environment_id = @environment_id AND sp.received_at >= @received_floor and sp.step_kind = 'chunk' and sp.status <> 'error' and coalesce(sp.ended_at, sp.started_at, sp.received_at) < @at::timestamptz and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)),
    w as materialized (
      
      select sp.seq, c.position as pos, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
             coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name, c.chunk_id,
             coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at, nullif(c.text_hash, '') as text_hash,
             nullif(sp.step_source_id, '') as own_source, nullif(sp.step_version_label, '') as own_version,
             nullif(sp.step_version_hash, '') as own_hash, sp.step_id_mode as id_mode,
             nullif(sp.step_chunker_version, '') as own_chunker
      from lw sp
      join lateral (select c.position, c.chunk_id, c.text_hash from span_chunk c
                    where c.span_id = sp.id and c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id) c on true),
    need as materialized (select distinct chunk_id from w where step_kind = 'upsert'),
    ch as (
      
      select sp.seq, c.position as pos, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
             coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name, c.chunk_id,
             coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at, nullif(c.text_hash, '') as text_hash,
             nullif(sp.step_source_id, '') as own_source, nullif(sp.step_version_label, '') as own_version,
             nullif(sp.step_version_hash, '') as own_hash, sp.step_id_mode as id_mode,
             nullif(sp.step_chunker_version, '') as own_chunker
      from lch sp
      join lateral (select c.position, c.chunk_id, c.text_hash from span_chunk c
                    where c.span_id = sp.id and c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id) c on true),
    raw as (select * from w union all select * from ch),
    keyed as (
      select r.*, max(case when r.step_kind = 'chunk'
                           then lpad((extract(epoch from r.observed_at) * 1000000)::bigint::text, 20, '0')
                                || lpad(r.seq::text, 20, '0')
                                || lpad(length(coalesce(r.own_source, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.own_version, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.own_hash, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.id_mode, ''))::text, 8, '0')
                                || coalesce(r.own_source, '') || coalesce(r.own_version, '')
                                || coalesce(r.own_hash, '') || coalesce(r.id_mode, '')
                                || coalesce(r.own_chunker, '') end collate "C")
                     over (partition by r.chunk_id collate "C" order by r.observed_at) as kv
      from raw r),
    sized as (
      select k.*, substr(k.kv, 41, 8)::int as ls, substr(k.kv, 49, 8)::int as lv,
             substr(k.kv, 57, 8)::int as lh, substr(k.kv, 65, 8)::int as lm
      from keyed k),
    keys as (
      select z.*, nullif(substr(z.kv, 73, z.ls), '') as k_source,
             nullif(substr(z.kv, 73 + z.ls, z.lv), '') as k_version,
             nullif(substr(z.kv, 73 + z.ls + z.lv, z.lh), '') as k_hash,
             nullif(substr(z.kv, 73 + z.ls + z.lv + z.lh, z.lm), '') as k_mode,
             nullif(substr(z.kv, 73 + z.ls + z.lv + z.lh + z.lm), '') as k_chunker,
             substr(z.kv, 21, 20)::bigint as k_seq
      from sized z),
    ce as (
    select e.seq, e.pos, 'pipeline'::text as origin, e.index_name, e.chunk_id,
           case when e.step_kind = 'delete' then 'delete' else 'insert' end as op,
           e.observed_at, null::timestamptz as since, null::float8 as poll_interval_s,
           case when e.text_hash is null then 'versions-only' else 'content-hashes' end as level,
           false as resync, e.text_hash,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_source else e.own_source end as source_id,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_version else e.own_version end as source_version,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_hash else e.own_hash end as source_hash,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_mode else e.id_mode end as id_mode,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_chunker else e.own_chunker end as chunker_version,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then 'chunk' else 'write' end as key_origin,
           e.trace_id, e.span_id, e.step_kind, e.service_name,
           case when e.step_kind = 'upsert' and e.kv is not null then e.k_seq end as key_seq
    from keys e
    where e.step_kind <> 'chunk')
    ,
last as (
  select distinct on (e.index_name, e.chunk_id) e.index_name, e.op, e.level, e.source_id, e.source_version
  from ce e
  order by e.index_name, e.chunk_id, e.observed_at desc, e.seq desc, e.pos desc)
select index_name::text as index_name, min(level)::text as level, count(*)::int as live,
       (count(*) filter (where source_id is not null and source_version is not null))::int as covered
from last
where op <> 'delete'
group by index_name order by index_name;

-- name: ChunkDaily :many
-- Inserts, updates, deletes and baselines per UTC day over the series window; a pipeline write is an update when the
-- chunk had an event before it. The history up to the end of the window is read once.
with lw as materialized (select sp.id, sp.seq, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
        sp.ended_at, sp.started_at, sp.received_at, sp.step_source_id, sp.step_version_label,
        sp.step_version_hash, sp.step_id_mode, sp.step_chunker_version
      from span sp
      where sp.tenant_id = @tenant_id AND sp.project_id = @project_id AND sp.environment_id = @environment_id AND sp.received_at >= @received_floor and sp.step_kind in ('upsert', 'delete') and sp.status <> 'error' and coalesce(sp.ended_at, sp.started_at, sp.received_at) < @range_to::timestamptz and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)),
    ce as (
    select e.seq, e.pos, 'pipeline'::text as origin, e.index_name, e.chunk_id,
           case when e.step_kind = 'delete' then 'delete' else 'insert' end as op,
           e.observed_at, null::timestamptz as since, null::float8 as poll_interval_s,
           case when e.text_hash is null then 'versions-only' else 'content-hashes' end as level,
           false as resync, e.text_hash,
           null::text as source_id,
           null::text as source_version,
           null::text as source_hash,
           null::text as id_mode,
           null::text as chunker_version,
           null::text as key_origin,
           e.trace_id, e.span_id, e.step_kind, e.service_name, null::bigint as key_seq
    from (
      select sp.seq, c.position as pos, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
             coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name, c.chunk_id,
             coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at, nullif(c.text_hash, '') as text_hash,
             nullif(sp.step_source_id, '') as own_source, nullif(sp.step_version_label, '') as own_version,
             nullif(sp.step_version_hash, '') as own_hash, sp.step_id_mode as id_mode,
             nullif(sp.step_chunker_version, '') as own_chunker
      from lw sp
      join lateral (select c.position, c.chunk_id, c.text_hash from span_chunk c
                    where c.span_id = sp.id and c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id) c on true) e),
allh as materialized (
  select e.index_name, e.chunk_id, e.observed_at, e.seq, e.pos, e.op, e.resync, e.origin
  from ce e),
h as materialized (
  select e.*, (lag(e.op) over (partition by e.index_name, e.chunk_id
                               order by e.observed_at, e.seq, e.pos)) is not null as had_prior
  from allh e),
d as (
  select e.observed_at,
         case when e.origin = 'pipeline' and e.op = 'insert' and e.had_prior
              then 'update' else e.op end as op,
         e.resync
  from h e
  where e.observed_at >= @range_from::timestamptz
    and e.observed_at < @range_to::timestamptz)
select to_char(e.observed_at at time zone 'UTC', 'YYYY-MM-DD')::text as day,
       (count(*) filter (where e.op = 'insert' and not e.resync))::int as inserts,
       (count(*) filter (where e.op = 'update' and not e.resync))::int as updates,
       (count(*) filter (where e.op = 'delete' and not e.resync))::int as deletes,
       (count(*) filter (where e.resync))::int as baselines
from d e
group by 1;

-- name: SourcesPage :many
-- The sources as of an instant: totals over every source and one page of rows (rn after row_offset), sorted deleted with
-- live chunks first, then index behind, then the newest change. The totals are the part 'totals', each row a part 'row'.
-- has_index is false when the environment has no index writes: the chunk side is then empty.
with lw as materialized (select sp.id, sp.seq, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
        sp.ended_at, sp.started_at, sp.received_at, sp.step_source_id, sp.step_version_label,
        sp.step_version_hash, sp.step_id_mode, sp.step_chunker_version
      from span sp
      where sp.tenant_id = @tenant_id AND sp.project_id = @project_id AND sp.environment_id = @environment_id AND sp.received_at >= @received_floor and sp.step_kind in ('upsert', 'delete') and sp.status <> 'error' and coalesce(sp.ended_at, sp.started_at, sp.received_at) < @at::timestamptz and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)),
    lch as materialized (select sp.id, sp.seq, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
        sp.ended_at, sp.started_at, sp.received_at, sp.step_source_id, sp.step_version_label,
        sp.step_version_hash, sp.step_id_mode, sp.step_chunker_version
      from span sp
      where sp.tenant_id = @tenant_id AND sp.project_id = @project_id AND sp.environment_id = @environment_id AND sp.received_at >= @received_floor and sp.step_kind = 'chunk' and sp.status <> 'error' and coalesce(sp.ended_at, sp.started_at, sp.received_at) < @at::timestamptz and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)),
    w as materialized (
      
      select sp.seq, c.position as pos, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
             coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name, c.chunk_id,
             coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at, nullif(c.text_hash, '') as text_hash,
             nullif(sp.step_source_id, '') as own_source, nullif(sp.step_version_label, '') as own_version,
             nullif(sp.step_version_hash, '') as own_hash, sp.step_id_mode as id_mode,
             nullif(sp.step_chunker_version, '') as own_chunker
      from lw sp
      join lateral (select c.position, c.chunk_id, c.text_hash from span_chunk c
                    where c.span_id = sp.id and c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id) c on true),
    need as materialized (select distinct chunk_id from w where step_kind = 'upsert'),
    ch as (
      
      select sp.seq, c.position as pos, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
             coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name, c.chunk_id,
             coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at, nullif(c.text_hash, '') as text_hash,
             nullif(sp.step_source_id, '') as own_source, nullif(sp.step_version_label, '') as own_version,
             nullif(sp.step_version_hash, '') as own_hash, sp.step_id_mode as id_mode,
             nullif(sp.step_chunker_version, '') as own_chunker
      from lch sp
      join lateral (select c.position, c.chunk_id, c.text_hash from span_chunk c
                    where c.span_id = sp.id and c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id) c on true),
    raw as (select * from w union all select * from ch),
    keyed as (
      select r.*, max(case when r.step_kind = 'chunk'
                           then lpad((extract(epoch from r.observed_at) * 1000000)::bigint::text, 20, '0')
                                || lpad(r.seq::text, 20, '0')
                                || lpad(length(coalesce(r.own_source, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.own_version, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.own_hash, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.id_mode, ''))::text, 8, '0')
                                || coalesce(r.own_source, '') || coalesce(r.own_version, '')
                                || coalesce(r.own_hash, '') || coalesce(r.id_mode, '')
                                || coalesce(r.own_chunker, '') end collate "C")
                     over (partition by r.chunk_id collate "C" order by r.observed_at) as kv
      from raw r),
    sized as (
      select k.*, substr(k.kv, 41, 8)::int as ls, substr(k.kv, 49, 8)::int as lv,
             substr(k.kv, 57, 8)::int as lh, substr(k.kv, 65, 8)::int as lm
      from keyed k),
    keys as (
      select z.*, nullif(substr(z.kv, 73, z.ls), '') as k_source,
             nullif(substr(z.kv, 73 + z.ls, z.lv), '') as k_version,
             nullif(substr(z.kv, 73 + z.ls + z.lv, z.lh), '') as k_hash,
             nullif(substr(z.kv, 73 + z.ls + z.lv + z.lh, z.lm), '') as k_mode,
             nullif(substr(z.kv, 73 + z.ls + z.lv + z.lh + z.lm), '') as k_chunker,
             substr(z.kv, 21, 20)::bigint as k_seq
      from sized z),
    ce as (
    select e.seq, e.pos, 'pipeline'::text as origin, e.index_name, e.chunk_id,
           case when e.step_kind = 'delete' then 'delete' else 'insert' end as op,
           e.observed_at, null::timestamptz as since, null::float8 as poll_interval_s,
           case when e.text_hash is null then 'versions-only' else 'content-hashes' end as level,
           false as resync, e.text_hash,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_source else e.own_source end as source_id,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_version else e.own_version end as source_version,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_hash else e.own_hash end as source_hash,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_mode else e.id_mode end as id_mode,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_chunker else e.own_chunker end as chunker_version,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then 'chunk' else 'write' end as key_origin,
           e.trace_id, e.span_id, e.step_kind, e.service_name,
           case when e.step_kind = 'upsert' and e.kv is not null then e.k_seq end as key_seq
    from keys e
    where e.step_kind <> 'chunk')
    ,
src as materialized (
  select e.* from (
    select sp.seq, 0 as pos, 'pipeline'::text as origin,
           coalesce(nullif(sp.service_name, ''), 'pipeline') as source_name,
           sp.step_source_id as source_id, 'document'::text as kind,
           case when sp.step_kind = 'delete' then 'delete' else 'update' end as op,
           nullif(sp.step_version_label, '') as version,
           nullif(sp.step_version_hash, '') as source_hash,
           case when nullif(sp.step_version_hash, '') is null then 'versions-only' else 'content-hashes' end as level,
           coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at,
           null::timestamptz as since, null::float8 as poll_interval_s, false as resync
    from span sp
    where sp.tenant_id = @tenant_id AND sp.project_id = @project_id AND sp.environment_id = @environment_id AND sp.received_at >= @received_floor and sp.step_kind in ('parse', 'delete')
      and nullif(sp.step_source_id, '') is not null and sp.status <> 'error'
      and (sp.step_kind = 'parse' or not exists (
             select 1 from span_chunk c where c.span_id = sp.id))
      and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)
    ) e
  where e.kind = 'document' and e.observed_at < @at::timestamptz),
cl as materialized (
  select distinct on (c.index_name, c.chunk_id) c.*
  from ce c
  where @has_index::boolean
  order by c.index_name, c.chunk_id, c.observed_at desc, c.seq desc, c.pos desc),
direct as materialized (
  select c.seq, 0 as pos, 'pipeline'::text as origin, c.index_name as source_name,
         c.source_id, 'document'::text as kind, 'update'::text as op,
         c.source_version as version, c.source_hash,
         case when c.source_hash is null then 'versions-only' else 'content-hashes' end as level,
         c.observed_at, null::timestamptz as since, null::float8 as poll_interval_s,
         false as resync
  from (select distinct on (c.index_name, c.source_id, c.source_version, c.source_hash) c.*
        from cl c
        where c.op <> 'delete' and c.source_id is not null
          and not exists (select 1 from src x where x.source_id = c.source_id)
        order by c.index_name, c.source_id, c.source_version, c.source_hash,
                 c.observed_at, c.seq, c.pos) c),
ev as materialized (
  select e.*,
         ((e.version, e.source_hash, e.op = 'delete') is distinct from
             (lag(e.version) over w, lag(e.source_hash) over w, lag(e.op = 'delete') over w)) as chg
  from (select * from src union all select * from direct) e
  window w as (partition by e.source_name, e.source_id order by e.observed_at, e.seq)),
last as materialized (
  select distinct on (e.source_name, e.source_id) e.source_name, e.source_id, e.op, e.version,
         e.source_hash, e.level, e.origin, e.first_obs, e.last_changed, e.changed
  from (select ev.*, min(ev.observed_at) over p as first_obs,
               max(ev.observed_at) filter (where not ev.resync and ev.chg) over p as last_changed,
               coalesce(bool_or(not ev.resync and ev.chg and ev.observed_at >= @range_from::timestamptz) over p, false)
                 as changed
        from ev window p as (partition by ev.source_name, ev.source_id)) e
  order by e.source_name, e.source_id, e.observed_at desc, e.seq desc),
grp as materialized (
  select x.source_id,
         count(*) filter (where x.tag = 'C')::int as chunks,
         array_agg(distinct x.hash) filter (where x.tag = 'C' and x.hash is not null) as hashes,
         coalesce(bool_or(x.hash is null) filter (where x.tag = 'C'), false) as any_null,
         bool_and(x.origin = 'pipeline') filter (where x.tag = 'C') as all_pipeline,
         (array_agg(x.hash order by x.observed_at desc, x.seq desc)
            filter (where x.tag = 'C'))[1] as newest_hash,
         (array_agg(x.version order by x.observed_at desc, x.seq desc)
            filter (where x.tag = 'C'))[1] as newest_version,
         jsonb_agg(jsonb_build_object('h', x.hash, 'v', x.version)) filter (where x.tag = 'C') as live,
         jsonb_agg(x.src_row) filter (where x.tag = 'L') as lasts
  from (select 'C'::text as tag, ci.source_id, ci.source_hash as hash,
               ci.source_version as version, ci.origin, ci.observed_at, ci.seq, null::jsonb as src_row
        from cl ci
        where ci.op <> 'delete' and ci.source_id is not null
        union all
        select 'L', l.source_id, null, null, null, null, null, to_jsonb(l) from last l) x
  group by x.source_id),
lz as (
  select v.source_id, v.chunks, v.hashes, v.any_null, v.all_pipeline, v.newest_hash, v.newest_version, v.live,
         (l.obj ->> 'source_name')::text as source_name, (l.obj ->> 'op')::text as op,
         (l.obj ->> 'version')::text as version, (l.obj ->> 'source_hash')::text as source_hash,
         (l.obj ->> 'level')::text as level, (l.obj ->> 'origin')::text as origin,
         (l.obj ->> 'first_obs')::timestamptz as first_obs, (l.obj ->> 'last_changed')::timestamptz as last_changed,
         (l.obj ->> 'changed')::boolean as changed
  from grp v
  cross join lateral jsonb_array_elements(v.lasts) as l(obj)),
s as (
  select l.source_name, l.source_id, l.op, l.version, l.source_hash as hash, l.level,
         l.first_obs, l.last_changed, l.changed,
         case when l.op = 'delete' then l.chunks
              else coalesce(u.n, l.chunks) end as chunks,
         (l.op = 'delete' and l.chunks > 0) as deleted_indexed,
         case when l.op = 'delete' then l.chunks = 0
              when not @has_index::boolean then null
              when l.origin = 'pipeline' and coalesce(l.all_pipeline, false) then
                case when l.chunks = 0 then false
                     when l.source_hash is not null and l.newest_hash is not null
                       then l.newest_hash = l.source_hash
                     when l.version is not null and l.version <> 'unversioned'
                          and l.newest_version is not null
                          and l.newest_version <> 'unversioned'
                       then l.newest_version = l.version
                     else null end
              when l.source_hash is null then null
              when l.chunks = 0 then false
              when l.any_null then null
              else l.hashes = array[l.source_hash] end as up_to_date,
         case when l.op = 'delete' or not @has_index::boolean then null
              when l.origin = 'pipeline' and coalesce(l.all_pipeline, false) then
                case when l.chunks = 0 then null
                     when (l.source_hash is not null and l.newest_hash is not null)
                          or (l.version is not null and l.version <> 'unversioned'
                              and l.newest_version is not null
                              and l.newest_version <> 'unversioned') then null
                     else 'pipeline_no_hash' end
              when l.source_hash is null then 'source_versions_only'
              when l.any_null then 'index_no_hash' end as unknown_why
  from lz l
  cross join lateral (
    select nullif(count(*), 0)::int as n
    from jsonb_array_elements(l.live) as c(obj)
    where case when l.source_hash is not null and (c.obj ->> 'h') is not null
                 then (c.obj ->> 'h') = l.source_hash
               when l.version is not null and l.version <> 'unversioned'
                    and (c.obj ->> 'v') is not null and (c.obj ->> 'v') <> 'unversioned'
                 then (c.obj ->> 'v') = l.version
               else true end) u),
ranked as materialized (
  select s.*, row_number() over (
    order by case when s.deleted_indexed then 0 when s.up_to_date is false and s.op <> 'delete'
                  then 1 else 2 end,
             s.last_changed desc nulls last, s.first_obs desc, s.source_name, s.source_id)::int
    as rn
  from s)
select 'totals'::text as part, to_jsonb(t) as body from (
  select count(*)::int as observed, (count(*) filter (where changed))::int as changed,
         (count(*) filter (where deleted_indexed))::int as deleted_indexed,
         (count(*) filter (where up_to_date is false and op <> 'delete'))::int as behind
  from ranked) t
union all
select 'row', to_jsonb(r) from (
  select rn, source_name, source_id, version, hash, level, op,
         to_char(last_changed at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') as last_changed_at, to_char(first_obs at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') as first_observed_at,
         chunks, up_to_date, unknown_why, deleted_indexed
  from ranked where rn > @row_offset::bigint order by rn limit @row_limit::bigint) r;

-- name: RecordsRead :many
-- The records read in the turns of the window grouped by declared data source with the records written, most records
-- first; one more row than the page asks for tells there is a next page.
with reads as (
  select nullif(d.declared ->> 'ctxflow.data.source', '') as data_source,
         count(distinct d.item_ref)::int as records
  from span
  join span_document d on d.span_id = span.id
  where span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @received_floor
          and span.received_at >= @range_from::timestamptz and span.received_at < @range_to::timestamptz
    and span.received_at <= @as_of::timestamptz
    and (span.tool_name is not null or span.tool_kind is not null) and span.tool_kind is distinct from 'select'
    and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = span.trace_id AND l.span_id = span.span_id AND l.seq > span.seq)
    and d.kind = 'record' and not d.dropped
    and nullif(d.declared ->> 'ctxflow.data.source', '') is not null
  group by 1
), writes as (
  select se.data_source as data_source,
         count(distinct se.source_id)::int as written
  from (
    select sp.id, sp.seq, r.position as pos, sp.trace_id, sp.span_id, sp.parent_span_id,
           coalesce(nullif(sp.service_name, ''), 'pipeline') as source_name,
           sp.obs_data_source as data_source, r.artifact_ref as source_id,
           case when starts_with(r.artifact_ref, sp.obs_data_source || '/')
                then substr(r.artifact_ref, length(sp.obs_data_source) + 2)
                else r.artifact_ref end as record_id,
           nullif(r.version_label, '') as version,
           coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at
    from span_artifact_ref r join span sp on sp.id = r.span_id and sp.received_at >= @received_floor
    where r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id and r.artifact_kind = 'record' and r.direction = 'output'
      and sp.step_kind = 'data-write' and sp.obs_data_source is not null
      and sp.status <> 'error'
      and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)) se
  where se.observed_at >= @range_from::timestamptz and se.observed_at < @range_to::timestamptz
    and se.observed_at <= @as_of::timestamptz
  group by 1
)
select coalesce(r.data_source, w.data_source)::text as data_source,
       coalesce(r.records, 0)::int as records, coalesce(w.written, 0)::int as written
from reads r full join writes w on w.data_source = r.data_source
order by 2 desc, 3 desc, 1
offset @row_offset::bigint limit @row_limit::bigint;

-- name: RecordVersions :many
-- The records of a window one by one: latest read, latest written version, writer and time, paged by offset.
with reads as (
  select d.item_ref as source_id, nullif(d.declared ->> 'ctxflow.data.source', '') as data_source,
         max(span.started_at) as last_read_at,
         count(distinct (span.trace_id, span.span_id, d.rank))::int as reads
  from span
  join span_document d on d.span_id = span.id
  where span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @received_floor
          and span.received_at >= @range_from::timestamptz and span.received_at < @range_to::timestamptz
    and span.received_at <= @as_of::timestamptz
    and (span.tool_name is not null or span.tool_kind is not null) and span.tool_kind is distinct from 'select'
    and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = span.trace_id AND l.span_id = span.span_id AND l.seq > span.seq)
    and d.kind = 'record' and not d.dropped
    and (sqlc.narg('source')::text is null or d.declared ->> 'ctxflow.data.source' = sqlc.narg('source')::text)
  group by 1, 2
), writes as (
  select distinct on (se.source_id, se.data_source)
         se.source_id, se.data_source, se.record_id, se.version as last_version,
         se.observed_at as last_written_at, se.source_name as writer,
         (count(*) over (partition by se.source_id, se.data_source))::int as writes
  from (
    select sp.id, sp.seq, r.position as pos, sp.trace_id, sp.span_id, sp.parent_span_id,
           coalesce(nullif(sp.service_name, ''), 'pipeline') as source_name,
           sp.obs_data_source as data_source, r.artifact_ref as source_id,
           case when starts_with(r.artifact_ref, sp.obs_data_source || '/')
                then substr(r.artifact_ref, length(sp.obs_data_source) + 2)
                else r.artifact_ref end as record_id,
           nullif(r.version_label, '') as version,
           coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at
    from span_artifact_ref r join span sp on sp.id = r.span_id and sp.received_at >= @received_floor
    where r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id and r.artifact_kind = 'record' and r.direction = 'output'
      and sp.step_kind = 'data-write' and sp.obs_data_source is not null
      and sp.status <> 'error'
      and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)) se
  where se.observed_at >= @range_from::timestamptz and se.observed_at < @range_to::timestamptz
    and se.observed_at <= @as_of::timestamptz
    and (sqlc.narg('source')::text is null or se.data_source = sqlc.narg('source')::text)
  order by se.source_id, se.data_source, se.observed_at desc, se.seq desc
)
select to_jsonb(x) as body from (
select coalesce(r.source_id, w.source_id) as source_id,
       coalesce(r.data_source, w.data_source) as data_source,
       coalesce(w.record_id,
         case when r.data_source is not null and starts_with(r.source_id, r.data_source || '/')
              then substr(r.source_id, length(r.data_source) + 2) end) as record_id,
       r.last_read_at as last_read_at, coalesce(r.reads, 0) as reads,
       w.last_version as last_version, w.last_written_at as last_written_at, w.writer as writer,
       coalesce(w.writes, 0) as writes
from reads r full join writes w
  on w.source_id = r.source_id and w.data_source is not distinct from r.data_source
order by greatest(r.last_read_at, w.last_written_at) desc, 1, 2
offset @row_offset::bigint limit @row_limit::bigint) x;

-- name: SourceTitles :many
-- The declared title of each source of source_ids: the last ctxflow.source_title a retrieval of one of its chunks declared.
select distinct on (k.source_id) k.source_id::text as source_key, t.title::text as title
from (
  select distinct r.artifact_ref as source_id, c.chunk_id
  from span_artifact_ref r join span_chunk c on c.span_id = r.span_id
  where r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id and r.artifact_kind = 'document'
    and r.artifact_ref = any(@source_ids::text[])) k
cross join lateral (
  select d.declared ->> 'ctxflow.source_title' as title, sp.started_at
  from span_document d join span sp on sp.id = d.span_id and sp.received_at >= @received_floor
  where d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id and d.item_ref = k.chunk_id and not d.dropped
    and nullif(d.declared ->> 'ctxflow.source_title', '') is not null
    and nullif(d.declared ->> 'ctxflow.source_id', '') = k.source_id
  order by sp.started_at desc nulls last, d.item_ref desc limit 1) t
order by k.source_id, t.started_at desc nulls last, k.chunk_id desc;

-- name: SourceVersions :many
-- Version series of the sources source_ids of one artifact kind: the versions the ingestion read, by first event time.
with seen as (
  select r.artifact_ref as source_key,
    nullif(nullif(coalesce(nullif(r.version_label, ''), sp.step_version_label), ''), 'unversioned') as version,
    nullif(coalesce(nullif(r.version_hash, ''), sp.step_version_hash), '') as hash,
    coalesce(sp.ended_at, sp.started_at, sp.received_at) as at
  from span_artifact_ref r join span sp on sp.id = r.span_id and sp.received_at >= @received_floor
  where r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id and r.artifact_kind = @kind::text
    and r.artifact_ref = any(@source_ids::text[]) and sp.status <> 'error'
    and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)),
owner as (
  select distinct on (source_key, hash) source_key, hash, version
  from seen where version is not null and hash is not null
  order by source_key, hash, at nulls last, version),
keyed as (
  select s.source_key, s.hash, s.at,
    coalesce(s.version, o.version) as version,
    coalesce(nullif(nullif(coalesce(s.version, o.version), ''), 'unversioned'), nullif(s.hash, '')) as val
  from seen s
  left join owner o on s.version is null and o.source_key = s.source_key and o.hash = s.hash),
firsts as (
  select source_key, val, min(at)::timestamptz as first_at, bool_or(version is not null) as by_version,
    coalesce(array_agg(distinct hash) filter (where version is not null and hash is not null), '{}') as hashes
  from keyed
  where val is not null
  group by 1, 2)
select source_key::text as source_key, val::text as val, by_version::boolean as by_version, coalesce(first_at, 'epoch')::timestamptz as first_at, (first_at is not null)::boolean as has_first_at,
  hashes::text[] as hashes,
  (row_number() over (partition by source_key order by first_at nulls last, val))::int as ordinal
from firsts
order by source_key, ordinal;

-- name: RetrievalIDCoverage :one
-- Coverage of retrieval ids over the newest 1000 retrieval or rerank calls of the environment: calls with an identified item over calls.
with recent as (
  select s.id, coalesce(s.pair_id, s.trace_id || '/' || s.span_id) as call_key
  from span s
  where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.tool_kind in ('retrieval', 'rerank')
  order by s.received_at desc limit 1000),
calls as (
  select r.call_key, bool_or(exists (
    select 1 from span_document d where d.span_id = r.id
      and d.identified and not d.dropped)) as identified
  from recent r group by r.call_key)
select (count(*) filter (where identified))::bigint as num, count(*)::bigint as den from calls;

-- name: NeverRetrievedDocuments :many
-- Documents (source_id over all indexes) with live chunks nobody retrieved, most such chunks first, keyset after
-- (cursor_never, cursor_key) when has_cursor. Every row carries the totals and the guard counts; an empty page is one row
-- with a null key.
with lw as materialized (select sp.id, sp.seq, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
        sp.ended_at, sp.started_at, sp.received_at, sp.step_source_id, sp.step_version_label,
        sp.step_version_hash, sp.step_id_mode, sp.step_chunker_version
      from span sp
      where sp.tenant_id = @tenant_id AND sp.project_id = @project_id AND sp.environment_id = @environment_id AND sp.received_at >= @received_floor and sp.step_kind in ('upsert', 'delete') and sp.status <> 'error' and coalesce(sp.ended_at, sp.started_at, sp.received_at) < @range_to::timestamptz and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)),
    lch as materialized (select sp.id, sp.seq, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
        sp.ended_at, sp.started_at, sp.received_at, sp.step_source_id, sp.step_version_label,
        sp.step_version_hash, sp.step_id_mode, sp.step_chunker_version
      from span sp
      where sp.tenant_id = @tenant_id AND sp.project_id = @project_id AND sp.environment_id = @environment_id AND sp.received_at >= @received_floor and sp.step_kind = 'chunk' and sp.status <> 'error' and coalesce(sp.ended_at, sp.started_at, sp.received_at) < @range_to::timestamptz and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)),
    w as materialized (
      
      select sp.seq, c.position as pos, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
             coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name, c.chunk_id,
             coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at, nullif(c.text_hash, '') as text_hash,
             nullif(sp.step_source_id, '') as own_source, nullif(sp.step_version_label, '') as own_version,
             nullif(sp.step_version_hash, '') as own_hash, sp.step_id_mode as id_mode,
             nullif(sp.step_chunker_version, '') as own_chunker
      from lw sp
      join lateral (select c.position, c.chunk_id, c.text_hash from span_chunk c
                    where c.span_id = sp.id and c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id) c on true),
    need as materialized (select distinct chunk_id from w where step_kind = 'upsert'),
    ch as (
      
      select sp.seq, c.position as pos, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
             coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name, c.chunk_id,
             coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at, nullif(c.text_hash, '') as text_hash,
             nullif(sp.step_source_id, '') as own_source, nullif(sp.step_version_label, '') as own_version,
             nullif(sp.step_version_hash, '') as own_hash, sp.step_id_mode as id_mode,
             nullif(sp.step_chunker_version, '') as own_chunker
      from lch sp
      join lateral (select c.position, c.chunk_id, c.text_hash from span_chunk c
                    where c.span_id = sp.id and c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id) c on true),
    raw as (select * from w union all select * from ch),
    keyed as (
      select r.*, max(case when r.step_kind = 'chunk'
                           then lpad((extract(epoch from r.observed_at) * 1000000)::bigint::text, 20, '0')
                                || lpad(r.seq::text, 20, '0')
                                || lpad(length(coalesce(r.own_source, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.own_version, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.own_hash, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.id_mode, ''))::text, 8, '0')
                                || coalesce(r.own_source, '') || coalesce(r.own_version, '')
                                || coalesce(r.own_hash, '') || coalesce(r.id_mode, '')
                                || coalesce(r.own_chunker, '') end collate "C")
                     over (partition by r.chunk_id collate "C" order by r.observed_at) as kv
      from raw r),
    sized as (
      select k.*, substr(k.kv, 41, 8)::int as ls, substr(k.kv, 49, 8)::int as lv,
             substr(k.kv, 57, 8)::int as lh, substr(k.kv, 65, 8)::int as lm
      from keyed k),
    keys as (
      select z.*, nullif(substr(z.kv, 73, z.ls), '') as k_source,
             nullif(substr(z.kv, 73 + z.ls, z.lv), '') as k_version,
             nullif(substr(z.kv, 73 + z.ls + z.lv, z.lh), '') as k_hash,
             nullif(substr(z.kv, 73 + z.ls + z.lv + z.lh, z.lm), '') as k_mode,
             nullif(substr(z.kv, 73 + z.ls + z.lv + z.lh + z.lm), '') as k_chunker,
             substr(z.kv, 21, 20)::bigint as k_seq
      from sized z),
    ce as (
    select e.seq, e.pos, 'pipeline'::text as origin, e.index_name, e.chunk_id,
           case when e.step_kind = 'delete' then 'delete' else 'insert' end as op,
           e.observed_at, null::timestamptz as since, null::float8 as poll_interval_s,
           case when e.text_hash is null then 'versions-only' else 'content-hashes' end as level,
           false as resync, e.text_hash,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_source else e.own_source end as source_id,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_version else e.own_version end as source_version,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_hash else e.own_hash end as source_hash,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_mode else e.id_mode end as id_mode,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_chunker else e.own_chunker end as chunker_version,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then 'chunk' else 'write' end as key_origin,
           e.trace_id, e.span_id, e.step_kind, e.service_name,
           case when e.step_kind = 'upsert' and e.kv is not null then e.k_seq end as key_seq
    from keys e
    where e.step_kind <> 'chunk')
    ,

ev as materialized (select * from ce),
stretch_marks as (
  select e.index_name, e.chunk_id, e.observed_at as valid_from, e.seq, e.pos,
         e.source_id, e.source_version,
         case when e.op <> 'delete' and coalesce(lag(e.op = 'delete') over w, true)
              then e.observed_at end as stretch_mark,
         (e.op <> 'delete'
          and (lead(e.observed_at) over w is null or lead(e.observed_at) over w > e.observed_at)
          and e.observed_at < @range_to::timestamptz
          and (lead(e.observed_at) over w is null
               or lead(e.observed_at) over w > @range_from::timestamptz)) as q
  from ev e
  window w as (partition by e.index_name, e.chunk_id order by e.observed_at, e.seq, e.pos)),
stretches as (
  select stretch_marks.*, max(stretch_marks.stretch_mark) over w as stretch_start,
         coalesce(bool_or(stretch_marks.q) over (w rows between 1 following and unbounded following), false) as later_q
  from stretch_marks
  window w as (partition by stretch_marks.index_name, stretch_marks.chunk_id order by stretch_marks.valid_from, stretch_marks.seq, stretch_marks.pos)),
live_stretches as materialized (
  select index_name, chunk_id, source_id, source_version, stretch_start as in_index_since
  from stretches where q and not later_q),
seen_items as materialized (
  select distinct d.item_ref, nullif(d.declared ->> 'ctxflow.source_id', '') as source_id
  from span
  join span_document d on d.span_id = span.id
  where span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @received_floor
        and span.received_at >= @range_from::timestamptz and span.received_at < @range_to::timestamptz and (span.tool_name is not null or span.tool_kind is not null)
    and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = span.trace_id AND l.span_id = span.span_id AND l.seq > span.seq)
    and d.kind = 'chunk' and not d.dropped),
seen as materialized (select distinct item_ref from seen_items),
seen_src as materialized (
  select source_id from seen_items where source_id is not null),
idx as materialized (select distinct chunk_id from ev),
live as (
  select l.*,
    (l.chunk_id in (select item_ref from seen)) as retrieved,
    (l.source_id is not null
      and l.source_id in (select source_id from seen_src)) as doc_retrieved
  from live_stretches l),
guard as (
  select count(*)::int as retrieved,
         (count(*) filter (where s.item_ref in (select chunk_id from idx)))::int as matched
  from seen s),
tot as (
  select count(*)::int as total,
    (count(*) filter (where not retrieved and not doc_retrieved))::int as never_total
  from live),
g as (
  select l.source_id, count(distinct l.index_name)::int as index_count, count(*)::int as live_chunks,
    (count(*) filter (where not l.retrieved and not l.doc_retrieved))::int as never,
    to_char(min(l.in_index_since) at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') as since,
    md5(jsonb_build_array(l.source_id)::text) as key
  from live l group by l.source_id
  having count(*) filter (where not l.retrieved and not l.doc_retrieved) > 0)
select to_jsonb(x) as body from (
  select tot.total, tot.never_total, guard.retrieved, guard.matched, p.*
  from tot cross join guard left join (
    select * from g
    where (not @has_cursor::boolean or g.never < @cursor_never::bigint
           or (g.never = @cursor_never::bigint and g.key > @cursor_key::text))
    order by g.never desc, g.key limit @row_limit::bigint) p on true
  order by p.never desc nulls last, p.key) x;

-- name: NeverRetrievedChunks :many
-- Live chunks nobody retrieved, longest in the index first, keyset after (cursor_since, cursor_key) when has_cursor.
-- Every row carries the totals and the guard counts; an empty page is one row with a null key.
with lw as materialized (select sp.id, sp.seq, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
        sp.ended_at, sp.started_at, sp.received_at, sp.step_source_id, sp.step_version_label,
        sp.step_version_hash, sp.step_id_mode, sp.step_chunker_version
      from span sp
      where sp.tenant_id = @tenant_id AND sp.project_id = @project_id AND sp.environment_id = @environment_id AND sp.received_at >= @received_floor and sp.step_kind in ('upsert', 'delete') and sp.status <> 'error' and coalesce(sp.ended_at, sp.started_at, sp.received_at) < @range_to::timestamptz and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)),
    lch as materialized (select sp.id, sp.seq, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
        sp.ended_at, sp.started_at, sp.received_at, sp.step_source_id, sp.step_version_label,
        sp.step_version_hash, sp.step_id_mode, sp.step_chunker_version
      from span sp
      where sp.tenant_id = @tenant_id AND sp.project_id = @project_id AND sp.environment_id = @environment_id AND sp.received_at >= @received_floor and sp.step_kind = 'chunk' and sp.status <> 'error' and coalesce(sp.ended_at, sp.started_at, sp.received_at) < @range_to::timestamptz and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)),
    w as materialized (
      
      select sp.seq, c.position as pos, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
             coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name, c.chunk_id,
             coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at, nullif(c.text_hash, '') as text_hash,
             nullif(sp.step_source_id, '') as own_source, nullif(sp.step_version_label, '') as own_version,
             nullif(sp.step_version_hash, '') as own_hash, sp.step_id_mode as id_mode,
             nullif(sp.step_chunker_version, '') as own_chunker
      from lw sp
      join lateral (select c.position, c.chunk_id, c.text_hash from span_chunk c
                    where c.span_id = sp.id and c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id) c on true),
    need as materialized (select distinct chunk_id from w where step_kind = 'upsert'),
    ch as (
      
      select sp.seq, c.position as pos, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
             coalesce(nullif(sp.service_name, ''), 'pipeline') as index_name, c.chunk_id,
             coalesce(sp.ended_at, sp.started_at, sp.received_at) as observed_at, nullif(c.text_hash, '') as text_hash,
             nullif(sp.step_source_id, '') as own_source, nullif(sp.step_version_label, '') as own_version,
             nullif(sp.step_version_hash, '') as own_hash, sp.step_id_mode as id_mode,
             nullif(sp.step_chunker_version, '') as own_chunker
      from lch sp
      join lateral (select c.position, c.chunk_id, c.text_hash from span_chunk c
                    where c.span_id = sp.id and c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id) c on true),
    raw as (select * from w union all select * from ch),
    keyed as (
      select r.*, max(case when r.step_kind = 'chunk'
                           then lpad((extract(epoch from r.observed_at) * 1000000)::bigint::text, 20, '0')
                                || lpad(r.seq::text, 20, '0')
                                || lpad(length(coalesce(r.own_source, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.own_version, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.own_hash, ''))::text, 8, '0')
                                || lpad(length(coalesce(r.id_mode, ''))::text, 8, '0')
                                || coalesce(r.own_source, '') || coalesce(r.own_version, '')
                                || coalesce(r.own_hash, '') || coalesce(r.id_mode, '')
                                || coalesce(r.own_chunker, '') end collate "C")
                     over (partition by r.chunk_id collate "C" order by r.observed_at) as kv
      from raw r),
    sized as (
      select k.*, substr(k.kv, 41, 8)::int as ls, substr(k.kv, 49, 8)::int as lv,
             substr(k.kv, 57, 8)::int as lh, substr(k.kv, 65, 8)::int as lm
      from keyed k),
    keys as (
      select z.*, nullif(substr(z.kv, 73, z.ls), '') as k_source,
             nullif(substr(z.kv, 73 + z.ls, z.lv), '') as k_version,
             nullif(substr(z.kv, 73 + z.ls + z.lv, z.lh), '') as k_hash,
             nullif(substr(z.kv, 73 + z.ls + z.lv + z.lh, z.lm), '') as k_mode,
             nullif(substr(z.kv, 73 + z.ls + z.lv + z.lh + z.lm), '') as k_chunker,
             substr(z.kv, 21, 20)::bigint as k_seq
      from sized z),
    ce as (
    select e.seq, e.pos, 'pipeline'::text as origin, e.index_name, e.chunk_id,
           case when e.step_kind = 'delete' then 'delete' else 'insert' end as op,
           e.observed_at, null::timestamptz as since, null::float8 as poll_interval_s,
           case when e.text_hash is null then 'versions-only' else 'content-hashes' end as level,
           false as resync, e.text_hash,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_source else e.own_source end as source_id,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_version else e.own_version end as source_version,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_hash else e.own_hash end as source_hash,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_mode else e.id_mode end as id_mode,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then e.k_chunker else e.own_chunker end as chunker_version,
           case when e.step_kind = 'delete' then null
                when e.kv is not null then 'chunk' else 'write' end as key_origin,
           e.trace_id, e.span_id, e.step_kind, e.service_name,
           case when e.step_kind = 'upsert' and e.kv is not null then e.k_seq end as key_seq
    from keys e
    where e.step_kind <> 'chunk')
    ,

ev as materialized (select * from ce),
stretch_marks as (
  select e.index_name, e.chunk_id, e.observed_at as valid_from, e.seq, e.pos,
         e.source_id, e.source_version,
         case when e.op <> 'delete' and coalesce(lag(e.op = 'delete') over w, true)
              then e.observed_at end as stretch_mark,
         (e.op <> 'delete'
          and (lead(e.observed_at) over w is null or lead(e.observed_at) over w > e.observed_at)
          and e.observed_at < @range_to::timestamptz
          and (lead(e.observed_at) over w is null
               or lead(e.observed_at) over w > @range_from::timestamptz)) as q
  from ev e
  window w as (partition by e.index_name, e.chunk_id order by e.observed_at, e.seq, e.pos)),
stretches as (
  select stretch_marks.*, max(stretch_marks.stretch_mark) over w as stretch_start,
         coalesce(bool_or(stretch_marks.q) over (w rows between 1 following and unbounded following), false) as later_q
  from stretch_marks
  window w as (partition by stretch_marks.index_name, stretch_marks.chunk_id order by stretch_marks.valid_from, stretch_marks.seq, stretch_marks.pos)),
live_stretches as materialized (
  select index_name, chunk_id, source_id, source_version, stretch_start as in_index_since
  from stretches where q and not later_q),
seen_items as materialized (
  select distinct d.item_ref, nullif(d.declared ->> 'ctxflow.source_id', '') as source_id
  from span
  join span_document d on d.span_id = span.id
  where span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @received_floor
        and span.received_at >= @range_from::timestamptz and span.received_at < @range_to::timestamptz and (span.tool_name is not null or span.tool_kind is not null)
    and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = span.trace_id AND l.span_id = span.span_id AND l.seq > span.seq)
    and d.kind = 'chunk' and not d.dropped),
seen as materialized (select distinct item_ref from seen_items),
seen_src as materialized (
  select source_id from seen_items where source_id is not null),
idx as materialized (select distinct chunk_id from ev),
live as (
  select l.*,
    (l.chunk_id in (select item_ref from seen)) as retrieved,
    (l.source_id is not null
      and l.source_id in (select source_id from seen_src)) as doc_retrieved
  from live_stretches l),
guard as (
  select count(*)::int as retrieved,
         (count(*) filter (where s.item_ref in (select chunk_id from idx)))::int as matched
  from seen s),
tot as (
  select count(*)::int as total, (count(*) filter (where not retrieved))::int as never_total
  from live),
c as (
  select l.index_name, l.chunk_id, l.source_id, l.source_version, l.in_index_since,
    md5(jsonb_build_array(l.index_name, l.chunk_id)::text) as key
  from live l where not l.retrieved)
select to_jsonb(x) as body from (
  select tot.total, tot.never_total, guard.retrieved, guard.matched, p.*
  from tot cross join guard left join (
    select c.index_name, c.chunk_id, c.source_id, c.source_version, c.in_index_since,
      to_char(c.in_index_since at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') as since,
      c.in_index_since::text as since_text, c.key
    from c where (not @has_cursor::boolean or (c.in_index_since, c.key) > ((@cursor_since::text)::timestamptz, @cursor_key::text))
    order by c.in_index_since, c.key limit @row_limit::bigint) p on true
  order by p.in_index_since, p.key) x;

-- name: Delivered :many
-- Items delivered by the tool and retrieval spans of the window, counted once per turn: the totals (part 'totals') and the
-- top documents (part 'doc'). An item is not delivered in a turn when a selection step left it out (a dropped row) and no
-- span gave it again after that step: the range form of the rule in rules_delivery.go. It adds no join, so that the plan
-- of the rows stays as it is, and its windows run only when the range holds a dropped row or an item known only by the
-- hash of its text. An item counts once per turn, with the document that any row of the turn declares for it. A failed
-- step adds no item, and neither does an item with no id and no text hash.
with recursive 
act as materialized (
  select distinct on (s.trace_id, s.span_id)
     s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
     s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref,
     s.agent_name, s.agent_key, s.service_name, s.ended_at, s.tool_side, s.tool_remote,
     s.pair_id, s.status, s.tool_status
  from span s
  where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    and s.received_at >= @range_from::timestamptz and s.received_at < @range_to::timestamptz
    and (s.turn_kind = 'agent' or s.llm_operation is not null or s.tool_name is not null or s.tool_kind is not null)
  order by s.trace_id, s.span_id, s.seq desc),
sub_up(trace_id, span_id, next, state, depth) as (
  select a.trace_id, a.span_id, a.parent_span_id, 0, 0
  from act a where a.turn_kind = 'agent' and a.parent_span_id is not null
  union all
  select u.trace_id, u.span_id, p.parent_span_id,
         case when p.turn_kind = 'agent' or p.tool_kind is not null then 1
              when p.step_name is not null then 2 else 0 end,
         u.depth + 1
  from sub_up u cross join lateral (
    select p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    from span p
    where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id AND p.received_at >= @received_floor
      and p.trace_id = u.trace_id and p.span_id = u.next
    order by p.seq desc nulls last limit 1) p
  where u.state = 0 and u.next is not null and u.depth < 32),
sub_roots as (select distinct trace_id, span_id from sub_up where state = 1),
agent_turn as (
  select a.trace_id, a.span_id as turn_span, a.started_at, coalesce(a.agent_name, a.agent_key) as agent,
         false as trace_turn, a.span_id as ref_span, a.agent_name, a.service_name as agent_service
  from act a
  left join act p on p.trace_id = a.trace_id and p.span_id = a.parent_span_id
                 and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null)
  where a.turn_kind = 'agent' and p.span_id is null and not exists (select 1 from sub_roots r where r.trace_id = a.trace_id and r.span_id = a.span_id)),
turns as materialized (
  select * from agent_turn
  union all
  select a.trace_id, null::text, min(a.started_at), null::text, true,
         (array_agg(a.span_id order by (a.parent_span_id is not null), a.started_at nulls last, a.span_id))[1],
         null::text, null::text
  from act a group by a.trace_id
  having not exists (select 1 from agent_turn t where t.trace_id = a.trace_id)),
retrieved_documents as materialized (
  select span.trace_id, span.span_id, span.parent_span_id, span.seq, span.started_at, span.ended_at, span.tool_kind,
    d.item_ref, d.kind, d.text_hash, d.dropped, d.rank,
    nullif(d.declared ->> 'ctxflow.source_id', '') as source_id,
    nullif(d.declared ->> 'ctxflow.source_title', '') as title
  from span
  join span_document d on d.span_id = span.id and d.item_ref not like 'unverifiable:%'
  where span.tenant_id = @tenant_id AND span.project_id = @project_id AND span.environment_id = @environment_id AND span.received_at >= @received_floor
          and span.received_at >= @range_from::timestamptz and span.received_at < @range_to::timestamptz and (span.tool_name is not null or span.tool_kind is not null)
    and NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = span.trace_id AND l.span_id = span.span_id AND l.seq > span.seq)
    and not (coalesce(span.tool_kind, '') in ('rerank', 'select') and coalesce(span.tool_status, span.status) is not distinct from 'error')),
sm as materialized (
  select distinct on (a.trace_id, a.span_id) a.trace_id, a.span_id, t.turn_span
  from act a join turns t on t.trace_id = a.trace_id
  where a.tool_name is not null or a.tool_kind is not null
  order by a.trace_id, a.span_id,
    (t.turn_span is not null and t.started_at <= a.started_at) desc, t.started_at desc nulls last),
placed as materialized (
  select r.trace_id, sm.turn_span, r.span_id, r.parent_span_id, r.seq, r.started_at, r.item_ref, r.kind, r.text_hash, r.dropped, r.rank,
    r.source_id, r.title, coalesce(r.started_at, r.ended_at) as first_at, coalesce(r.ended_at, r.started_at) as last_at,
    coalesce(r.tool_kind in ('rerank', 'select'), false) as is_step
  from retrieved_documents r join sm on sm.trace_id = r.trace_id and sm.span_id = r.span_id),
to_judge as materialized (select exists (select 1 from placed where dropped or item_ref = 'hash:' || text_hash) as yes),
-- An item known only by the hash of its text is the item of the turn with that hash and an id.
named as (
  select p.*, first_value(p.item_ref) over (partition by p.trace_id, p.turn_span, p.kind, p.text_hash
    order by (p.item_ref = 'hash:' || p.text_hash), p.first_at, p.span_id, p.rank) as id_of_hash
  from placed p where (select yes from to_judge)),
keyed as (
  select n.*, case when n.item_ref = 'hash:' || n.text_hash then coalesce(n.id_of_hash, n.item_ref) else n.item_ref end as item_key
  from named n),
-- The last step of the turn that left each item out, on every row of the item (dropped rows sort first).
last_drop as (
  select k.*,
    first_value(k.dropped) over w as was_dropped, first_value(k.span_id) over w as step_span,
    first_value(k.parent_span_id) over w as step_parent, first_value(k.first_at) over w as step_first,
    first_value(k.last_at) over w as step_last, first_value(k.seq) over w as step_seq
  from keyed k
  window w as (partition by k.trace_id, k.turn_span, k.kind, k.item_key
    order by k.dropped desc, k.last_at desc nulls last, k.first_at desc nulls last, k.seq desc)),
-- Given again: passed on by a span that does not precede that step (see precedes in rules_delivery.go).
judged as (
  select l.*, bool_or(not l.dropped and not case
      when l.span_id = l.step_span then false
      when l.parent_span_id = l.step_span and not coalesce(l.first_at - l.step_last > interval '1 millisecond', false) then true
      when l.step_parent = l.span_id and not coalesce(l.step_first - l.last_at > interval '1 millisecond', false) then false
      when l.first_at is null or l.step_first is null then false
      when (l.last_at <= l.step_first) <> (l.step_last <= l.first_at) then l.last_at <= l.step_first
      else (l.first_at, l.is_step::int, l.seq) < (l.step_first, 1, l.step_seq)
        and l.last_at - l.step_first <= interval '1 millisecond' end)
    over (partition by l.trace_id, l.turn_span, l.kind, l.item_key) as given_again
  from last_drop l),
-- Every row of a delivered item, the dropped ones too: any of them can declare its document.
delivered as (
  select j.trace_id, j.turn_span, j.item_key as item_ref, j.kind, j.source_id, j.title, j.started_at
  from judged j where not j.was_dropped or j.given_again
  union all
  select p.trace_id, p.turn_span, p.item_ref, p.kind, p.source_id, p.title, p.started_at
  from placed p where not (select yes from to_judge)),
d as materialized (
  select distinct on (x.trace_id, x.turn_span, x.kind, x.item_ref)
    x.trace_id, x.turn_span, x.item_ref, x.kind, x.source_id, x.title
  from delivered x
  order by x.trace_id, x.turn_span, x.kind, x.item_ref, (x.source_id is null), (x.title is null), x.started_at desc nulls last, x.source_id),
n_turns as (select count(*)::int as n from turns),
per_trace as (select trace_id, turn_span, count(*)::int as n from d group by trace_id, turn_span),
per_turn as (
  select n from per_trace
  union all
  select 0 from generate_series(1, greatest((select n from n_turns) - (select count(*) from per_trace), 0))),
totals as (
  select (select n from n_turns) as turns, coalesce(sum(n), 0)::int as chunks,
    array[(count(*) filter (where n >= 0 and n <= 0))::int, (count(*) filter (where n >= 1 and n <= 1))::int, (count(*) filter (where n >= 2 and n <= 3))::int, (count(*) filter (where n >= 4 and n <= 6))::int, (count(*) filter (where n >= 7 and true))::int] as buckets
  from per_turn),
docs as (
  select source_id, (array_agg(title) filter (where title is not null))[1] as title,
    count(*)::int as delivered, count(distinct (trace_id, turn_span))::int as turns
  from d where source_id is not null and kind = 'chunk'
  group by source_id
  order by delivered desc, source_id
  limit 5)
select 'totals'::text as part, to_jsonb(totals) as body from totals
union all
select 'doc', to_jsonb(docs) from docs;

-- name: SignalTimes :one
-- First and last time of each present signal: the oldest and newest span (by receipt) that supports it. The time is the
-- start of the earliest agent span of that span's trace (the turn), else the span's own start. An arm whose flag is false
-- is not read (an absent probe can cost a scan). A JSON object: sqlc loses the nullability of a cast.
select jsonb_build_object('agent_turns_first', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @agent_turns::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and (s.turn_kind = 'agent' or s.llm_operation is not null or s.tool_name is not null or s.tool_kind is not null)) q order by q.received_at asc, q.started_at asc limit 1)) p order by p.received_at asc, p.started_at asc limit 1),
  'agent_turns_last', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @agent_turns::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and (s.turn_kind = 'agent' or s.llm_operation is not null or s.tool_name is not null or s.tool_kind is not null)) q order by q.received_at desc, q.started_at desc limit 1)) p order by p.received_at desc, p.started_at desc limit 1),
  'identity_first', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @identity_conversation::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.conversation_key is not null) q order by q.received_at asc, q.started_at asc limit 1) union all (select * from (select s.received_at, s.trace_id, s.started_at from span s where @identity_user::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.end_user_ref is not null) q order by q.received_at asc, q.started_at asc limit 1)) p order by p.received_at asc, p.started_at asc limit 1),
  'identity_last', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @identity_conversation::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.conversation_key is not null) q order by q.received_at desc, q.started_at desc limit 1) union all (select * from (select s.received_at, s.trace_id, s.started_at from span s where @identity_user::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.end_user_ref is not null) q order by q.received_at desc, q.started_at desc limit 1)) p order by p.received_at desc, p.started_at desc limit 1),
  'tools_first', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @tools_tool::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.tool_kind = 'tool') q order by q.received_at asc, q.started_at asc limit 1) union all (select * from (select s.received_at, s.trace_id, s.started_at from span s where @tools_retrieval::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.tool_kind = 'retrieval' and s.tool_name <> 'retrieval') q order by q.received_at asc, q.started_at asc limit 1)) p order by p.received_at asc, p.started_at asc limit 1),
  'tools_last', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @tools_tool::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.tool_kind = 'tool') q order by q.received_at desc, q.started_at desc limit 1) union all (select * from (select s.received_at, s.trace_id, s.started_at from span s where @tools_retrieval::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.tool_kind = 'retrieval' and s.tool_name <> 'retrieval') q order by q.received_at desc, q.started_at desc limit 1)) p order by p.received_at desc, p.started_at desc limit 1),
  'retrieval_ids_first', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @retrieval_ids::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and (s.tool_name is not null or s.tool_kind is not null) and exists (select 1 from span_document d where d.span_id = s.id and not d.dropped and d.identified)) q order by q.received_at asc, q.started_at asc limit 1)) p order by p.received_at asc, p.started_at asc limit 1),
  'retrieval_ids_last', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @retrieval_ids::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and (s.tool_name is not null or s.tool_kind is not null) and exists (select 1 from span_document d where d.span_id = s.id and not d.dropped and d.identified)) q order by q.received_at desc, q.started_at desc limit 1)) p order by p.received_at desc, p.started_at desc limit 1),
  'item_metadata_first', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @item_metadata::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and (s.tool_name is not null or s.tool_kind is not null) and exists (select 1 from span_document d where d.span_id = s.id and not d.dropped and d.declared is not null and d.declared <> '{}'::jsonb)) q order by q.received_at asc, q.started_at asc limit 1)) p order by p.received_at asc, p.started_at asc limit 1),
  'item_metadata_last', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @item_metadata::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and (s.tool_name is not null or s.tool_kind is not null) and exists (select 1 from span_document d where d.span_id = s.id and not d.dropped and d.declared is not null and d.declared <> '{}'::jsonb)) q order by q.received_at desc, q.started_at desc limit 1)) p order by p.received_at desc, p.started_at desc limit 1),
  'item_hash_first', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @item_hash::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and (s.tool_name is not null or s.tool_kind is not null) and exists (select 1 from span_document d where d.span_id = s.id and not d.dropped and d.content_hash is not null)) q order by q.received_at asc, q.started_at asc limit 1)) p order by p.received_at asc, p.started_at asc limit 1),
  'item_hash_last', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @item_hash::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and (s.tool_name is not null or s.tool_kind is not null) and exists (select 1 from span_document d where d.span_id = s.id and not d.dropped and d.content_hash is not null)) q order by q.received_at desc, q.started_at desc limit 1)) p order by p.received_at desc, p.started_at desc limit 1),
  'index_writes_first', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @index_writes_upsert::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.status <> 'error' and s.step_kind = 'upsert' and exists (select 1 from span_chunk c where c.span_id = s.id and c.chunk_id <> '')) q order by q.received_at asc, q.started_at asc limit 1) union all (select * from (select s.received_at, s.trace_id, s.started_at from span s where @index_writes_delete::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.status <> 'error' and s.step_kind = 'delete' and exists (select 1 from span_chunk c where c.span_id = s.id and c.chunk_id <> '')) q order by q.received_at asc, q.started_at asc limit 1)) p order by p.received_at asc, p.started_at asc limit 1),
  'index_writes_last', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @index_writes_upsert::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.status <> 'error' and s.step_kind = 'upsert' and exists (select 1 from span_chunk c where c.span_id = s.id and c.chunk_id <> '')) q order by q.received_at desc, q.started_at desc limit 1) union all (select * from (select s.received_at, s.trace_id, s.started_at from span s where @index_writes_delete::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.status <> 'error' and s.step_kind = 'delete' and exists (select 1 from span_chunk c where c.span_id = s.id and c.chunk_id <> '')) q order by q.received_at desc, q.started_at desc limit 1)) p order by p.received_at desc, p.started_at desc limit 1),
  'source_reads_first', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @source_reads_parse::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.status <> 'error' and s.step_kind = 'parse' and s.step_source_id <> '' and (s.step_version_label <> '' or s.step_version_hash <> '')) q order by q.received_at asc, q.started_at asc limit 1) union all (select * from (select s.received_at, s.trace_id, s.started_at from span s where @source_reads_delete::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.status <> 'error' and s.step_kind = 'delete' and s.step_source_id <> '' and not exists (select 1 from span_chunk c where c.span_id = s.id)) q order by q.received_at asc, q.started_at asc limit 1) union all (select * from (select s.received_at, s.trace_id, s.started_at from span s where @source_reads_write::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.status <> 'error' and s.step_kind = 'data-write' and exists (select 1 from span_artifact_ref r where r.span_id = s.id and r.artifact_kind = 'record' and r.direction = 'output')) q order by q.received_at asc, q.started_at asc limit 1)) p order by p.received_at asc, p.started_at asc limit 1),
  'source_reads_last', (select coalesce((select min(a.started_at) from span a where a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= @received_floor and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at) from ((select * from (select s.received_at, s.trace_id, s.started_at from span s where @source_reads_parse::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.status <> 'error' and s.step_kind = 'parse' and s.step_source_id <> '' and (s.step_version_label <> '' or s.step_version_hash <> '')) q order by q.received_at desc, q.started_at desc limit 1) union all (select * from (select s.received_at, s.trace_id, s.started_at from span s where @source_reads_delete::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.status <> 'error' and s.step_kind = 'delete' and s.step_source_id <> '' and not exists (select 1 from span_chunk c where c.span_id = s.id)) q order by q.received_at desc, q.started_at desc limit 1) union all (select * from (select s.received_at, s.trace_id, s.started_at from span s where @source_reads_write::boolean and s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and s.status <> 'error' and s.step_kind = 'data-write' and exists (select 1 from span_artifact_ref r where r.span_id = s.id and r.artifact_kind = 'record' and r.direction = 'output')) q order by q.received_at desc, q.started_at desc limit 1)) p order by p.received_at desc, p.started_at desc limit 1)) as body;

-- name: DerivedCalls :many
-- Latest call (HTTP, database or MCP), turn or not, among the newest 5000 spans.
select coalesce(w.started_at, w.ended_at, w.received_at)::timestamptz as at
from (
  select s.id, s.started_at, s.ended_at, s.received_at, s.app_protocol, s.tool_name, s.tool_kind
  from span s
  where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor 
  order by s.received_at desc limit 5000) w
where w.app_protocol is not null
order by coalesce(w.started_at, w.ended_at, w.received_at) desc, w.id desc limit 1;

-- name: DerivedRecordReads :many
-- Newest tool span that read a record item (a select step only passes on what was read), among the newest 5000 activity
-- spans.
select coalesce(w.started_at, w.ended_at, w.received_at)::timestamptz as at
from (
  select s.id, s.started_at, s.ended_at, s.received_at, s.app_protocol, s.tool_name, s.tool_kind
  from span s
  where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor and (s.turn_kind = 'agent' or s.llm_operation is not null or s.tool_name is not null or s.tool_kind is not null)
  order by s.received_at desc limit 5000) w
where (w.tool_name is not null or w.tool_kind is not null) and w.tool_kind is distinct from 'select' and exists (select 1 from span_document d where d.span_id = w.id and d.kind = 'record' and not d.dropped)
order by coalesce(w.started_at, w.ended_at, w.received_at) desc, w.id desc limit 1;

-- name: DerivedRecordWrites :many
-- Newest event of the newest 5000 successful data.write spans that wrote records.
select coalesce(w.started_at, w.ended_at, w.received_at)::timestamptz as at
from (
  select s.id, s.started_at, s.ended_at, s.received_at
  from span s
  where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
    and s.step_kind = 'data-write' and s.status <> 'error' and exists (
      select 1 from span_artifact_ref r where r.span_id = s.id
        and r.artifact_kind = 'record' and r.direction = 'output')
  order by s.received_at desc limit 5000) w
order by coalesce(w.started_at, w.ended_at, w.received_at) desc, w.id desc limit 1;

-- name: IgnoredAttributes :one
-- The ignored attributes of an environment as the ingest stores them: one bucket per UTC day.
select ignored_attributes from environment where tenant_id = @tenant_id and id = @environment_id;
