-- Queries of the lineage engine. Every read of `span` shows only rows received at or after the retention floor.

-- name: LineageChunkEvents :many
-- The index writes and deletes of these chunks (span_chunk rows of the upsert and delete spans that did not fail),
-- latest version of each span. The declared source keys of an upsert come from the latest chunk span that declares the chunk id at
-- or before it, in any trace (key_seq is that span); only when none does, from the upsert. The writes are narrowed
-- first by the chunk ids; the chunk spans are read by the distinct chunk ids left.
WITH w AS MATERIALIZED (
  SELECT sp.seq, c.position AS pos, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
         coalesce(nullif(sp.service_name, ''), 'pipeline') AS index_name, c.chunk_id,
         coalesce(sp.ended_at, sp.started_at, sp.received_at) AS observed_at, nullif(c.text_hash, '') AS text_hash,
         nullif(sp.step_source_id, '') AS own_source, nullif(sp.step_version_label, '') AS own_version,
         nullif(sp.step_version_hash, '') AS own_hash, sp.step_id_mode AS id_mode,
         nullif(sp.step_chunker_version, '') AS own_chunker
  FROM span_chunk c JOIN span sp ON sp.id = c.span_id
  WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
    AND sp.step_kind IN ('upsert', 'delete') AND c.chunk_id = ANY(@chunk_ids::text[])
    AND sp.status <> 'error' AND sp.received_at >= @floor
    AND NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id
          AND l.environment_id = @environment_id AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)),
need AS MATERIALIZED (SELECT DISTINCT chunk_id FROM w WHERE step_kind = 'upsert'),
ch AS (
  SELECT sp.seq, c.position AS pos, sp.trace_id, sp.span_id, sp.step_kind, sp.service_name,
         coalesce(nullif(sp.service_name, ''), 'pipeline') AS index_name, c.chunk_id,
         coalesce(greatest(sp.ended_at - interval '1 millisecond', sp.started_at), sp.received_at) AS observed_at, nullif(c.text_hash, '') AS text_hash,
         nullif(sp.step_source_id, '') AS own_source, nullif(sp.step_version_label, '') AS own_version,
         nullif(sp.step_version_hash, '') AS own_hash, sp.step_id_mode AS id_mode,
         nullif(sp.step_chunker_version, '') AS own_chunker
  FROM span_chunk c JOIN span sp ON sp.id = c.span_id AND sp.step_kind = 'chunk'
  WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
    AND c.chunk_id IN (SELECT n.chunk_id FROM need n)
    AND sp.status <> 'error' AND sp.received_at >= @floor
    AND NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id
          AND l.environment_id = @environment_id AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)),
raw AS (SELECT * FROM w UNION ALL SELECT * FROM ch),
keyed AS (
  -- One text per chunk row: the time (microseconds) and seq of the latest chunk span at or before it, the length of each
  -- key, then the keys (safe for any text). The window is by event time only, so a chunk span at the same time counts.
  -- A chunk span counts from a millisecond before its end, never before its start: a client may take starts in whole
  -- milliseconds and add finer durations, so the write that followed it can seem to end first.
  SELECT r.*, max(CASE WHEN r.step_kind = 'chunk'
                       THEN lpad((extract(epoch FROM r.observed_at) * 1000000)::bigint::text, 20, '0')
                            || lpad(r.seq::text, 20, '0')
                            || lpad(length(coalesce(r.own_source, ''))::text, 8, '0')
                            || lpad(length(coalesce(r.own_version, ''))::text, 8, '0')
                            || lpad(length(coalesce(r.own_hash, ''))::text, 8, '0')
                            || lpad(length(coalesce(r.id_mode, ''))::text, 8, '0')
                            || coalesce(r.own_source, '') || coalesce(r.own_version, '')
                            || coalesce(r.own_hash, '') || coalesce(r.id_mode, '')
                            || coalesce(r.own_chunker, '') END COLLATE "C")
                 OVER (PARTITION BY r.chunk_id COLLATE "C" ORDER BY r.observed_at) AS kv
  FROM raw r),
sized AS (
  SELECT k.*, substr(k.kv, 41, 8)::int AS ls, substr(k.kv, 49, 8)::int AS lv,
         substr(k.kv, 57, 8)::int AS lh, substr(k.kv, 65, 8)::int AS lm
  FROM keyed k),
keys AS (
  SELECT z.*, nullif(substr(z.kv, 73, z.ls), '') AS k_source,
         nullif(substr(z.kv, 73 + z.ls, z.lv), '') AS k_version,
         nullif(substr(z.kv, 73 + z.ls + z.lv, z.lh), '') AS k_hash,
         substr(z.kv, 21, 20)::bigint AS k_seq
  FROM sized z)
SELECT jsonb_build_object(
  'seq', e.seq, 'step_kind', e.step_kind, 'service_name', e.service_name, 'chunk_id', e.chunk_id,
  'at', (extract(epoch FROM e.observed_at) * 1000000)::float8,
  'source_id', CASE WHEN e.step_kind = 'delete' THEN NULL WHEN e.kv IS NOT NULL THEN e.k_source ELSE e.own_source END,
  'source_version', CASE WHEN e.step_kind = 'delete' THEN NULL WHEN e.kv IS NOT NULL THEN e.k_version ELSE e.own_version END,
  'source_hash', CASE WHEN e.step_kind = 'delete' THEN NULL WHEN e.kv IS NOT NULL THEN e.k_hash ELSE e.own_hash END,
  'key_seq', CASE WHEN e.step_kind = 'upsert' AND e.kv IS NOT NULL THEN e.k_seq END) AS body
FROM keys e
WHERE e.step_kind <> 'chunk';

-- name: LineageFirstObserved :many
-- The first event time of each of these index names (any chunk), in microseconds.
SELECT s.service_name::text AS name, coalesce((min(extract(epoch FROM s.ended_at) * 1000000))::float8, 0)::float8 AS first_at
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.service_name = ANY(@names::text[]) AND s.step_kind IN ('upsert', 'delete') AND s.received_at >= @floor
GROUP BY 1;

-- name: LineageDocumentSourceEvents :many
-- The pipeline source events of documents: their parses and deletes (ingest steps with step_source_id), the latest version of
-- each span that did not fail (a failed version is skipped, so an older version that did not fail stands in);
-- a delete that names chunk ids deletes those chunks only.
SELECT DISTINCT ON (s.trace_id, s.span_id)
       s.seq, s.step_kind::text AS step_kind, s.service_name, s.step_source_id::text AS source_id,
       coalesce((extract(epoch FROM s.ended_at) * 1000000)::float8, 0)::float8 AS at,
       s.step_version_hash AS hash, s.step_version_label AS version
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.step_kind IN ('parse', 'delete') AND s.status <> 'error' AND s.received_at >= @floor
  AND s.step_source_id = ANY(@source_keys::text[])
  AND (s.step_kind = 'parse' OR NOT EXISTS (SELECT 1 FROM span_chunk c WHERE c.span_id = s.id))
ORDER BY s.trace_id, s.span_id, s.seq DESC;

-- name: LineageRecordSourceEvents :many
-- The pipeline source events of records: their writes (record_write spans with an output record ref), the latest version of
-- each span that did not fail (a failed version is skipped, so an older version that did not fail stands in).
SELECT DISTINCT ON (s.trace_id, s.span_id, r.artifact_ref)
       s.seq, s.service_name, r.artifact_ref::text AS ref,
       coalesce((extract(epoch FROM s.ended_at) * 1000000)::float8, 0)::float8 AS at, r.version_label AS version
FROM span_artifact_ref r JOIN span s ON s.id = r.span_id
WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
  AND r.artifact_kind = 'record' AND r.direction = 'output' AND r.artifact_ref = ANY(@source_keys::text[])
  AND s.obs_kind = 'record_write' AND s.status <> 'error' AND s.received_at >= @floor
ORDER BY s.trace_id, s.span_id, r.artifact_ref, s.seq DESC;

-- name: LineageSliceItems :many
-- The retrieved items of a slice, one per (turn, chunk), from span_document of the tool spans received in the window
-- (a nil bound is open), narrowed first by window and agent (the turn spans of the agent that are no sub-agent: the
-- walk up the parent chain stops at an agent or tool span, or a step span). The newest calls are kept: more than
-- call_budget calls tells the read was cut, and `cut_at` is then the start of the oldest call looked at, null when a
-- call without a start was looked at (they come last, so only such calls were left out). The turn of an item is its
-- trace, the time its call's start.
WITH RECURSIVE cand AS MATERIALIZED (
  SELECT m.trace_id, m.span_id, m.parent_span_id FROM span m
  WHERE sqlc.narg('agent')::text IS NOT NULL
    AND m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id
    AND m.received_at >= @floor AND m.turn_kind = 'agent'
    AND coalesce(m.agent_name, m.agent_key) = sqlc.narg('agent')::text),
sub_up(trace_id, span_id, next, state, depth) AS (
  SELECT c.trace_id, c.span_id, c.parent_span_id, 0, 0 FROM cand c WHERE c.parent_span_id IS NOT NULL
  UNION ALL
  SELECT u.trace_id, u.span_id, p.parent_span_id,
         CASE WHEN p.turn_kind = 'agent' OR p.tool_kind IS NOT NULL THEN 1 WHEN p.step_name IS NOT NULL THEN 2 ELSE 0 END,
         u.depth + 1
  FROM sub_up u CROSS JOIN LATERAL (
    SELECT p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name FROM span p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
      AND p.received_at >= @floor AND p.trace_id = u.trace_id AND p.span_id = u.next
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
sub_roots AS (SELECT DISTINCT trace_id, span_id FROM sub_up WHERE state = 1),
agent_traces AS (
  SELECT c.trace_id FROM cand c
  WHERE NOT EXISTS (SELECT 1 FROM sub_roots r WHERE r.trace_id = c.trace_id AND r.span_id = c.span_id)
  GROUP BY c.trace_id),
calls AS MATERIALIZED (
  SELECT DISTINCT ON (s.trace_id, s.span_id) s.id, s.seq, s.trace_id, s.span_id, s.started_at, s.received_at
  FROM span s
  WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
    AND s.received_at >= @floor
    AND (sqlc.narg('from_at')::timestamptz IS NULL OR s.received_at >= sqlc.narg('from_at')::timestamptz)
    AND (sqlc.narg('to_at')::timestamptz IS NULL OR s.received_at < sqlc.narg('to_at')::timestamptz)
    AND (s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL)
    AND (sqlc.narg('agent')::text IS NULL OR s.trace_id IN (SELECT t.trace_id FROM agent_traces t))
  ORDER BY s.trace_id, s.span_id, s.seq DESC),
newest AS MATERIALIZED (
  SELECT * FROM calls c ORDER BY c.started_at DESC NULLS LAST, c.id DESC LIMIT @call_limit::bigint),
items AS (
  SELECT DISTINCT ON (c.trace_id, d.item_ref) c.trace_id, d.item_ref, d.kind, d.verifiable,
         d.declared, (extract(epoch FROM c.started_at) * 1000000)::float8 AS t,
         c.started_at AS started_at, c.received_at, c.id
  FROM newest c JOIN span_document d ON d.span_id = c.id
  WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id AND NOT d.dropped
  ORDER BY c.trace_id, d.item_ref, (d.declared ->> 'ctxflow.source_id' IS NULL), c.id)
SELECT jsonb_build_object(
  'trace_id', items.trace_id, 'item_ref', items.item_ref, 'kind', items.kind, 'verifiable', items.verifiable,
  'declared', items.declared, 't', items.t, 'started_at', items.started_at, 'received_at', items.received_at,
  'calls_cut', (SELECT count(*) FROM newest) > @call_budget::bigint,
  'cut_at', (SELECT CASE WHEN count(*) = count(n.started_at) THEN min(n.started_at) END FROM newest n)) AS body
FROM items
ORDER BY items.started_at DESC NULLS LAST, items.id DESC, items.trace_id, items.item_ref
LIMIT @row_limit::bigint;

-- name: LineageProbeItems :many
-- The items of the newest tool spans of the scope by arrival (no more than span_limit spans), without resolving
-- versions: enough to find one item with a known state.
WITH RECURSIVE cand AS MATERIALIZED (
  SELECT m.trace_id, m.span_id, m.parent_span_id FROM span m
  WHERE sqlc.narg('agent')::text IS NOT NULL
    AND m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id
    AND m.received_at >= @floor AND m.turn_kind = 'agent'
    AND coalesce(m.agent_name, m.agent_key) = sqlc.narg('agent')::text),
sub_up(trace_id, span_id, next, state, depth) AS (
  SELECT c.trace_id, c.span_id, c.parent_span_id, 0, 0 FROM cand c WHERE c.parent_span_id IS NOT NULL
  UNION ALL
  SELECT u.trace_id, u.span_id, p.parent_span_id,
         CASE WHEN p.turn_kind = 'agent' OR p.tool_kind IS NOT NULL THEN 1 WHEN p.step_name IS NOT NULL THEN 2 ELSE 0 END,
         u.depth + 1
  FROM sub_up u CROSS JOIN LATERAL (
    SELECT p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name FROM span p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
      AND p.received_at >= @floor AND p.trace_id = u.trace_id AND p.span_id = u.next
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
sub_roots AS (SELECT DISTINCT trace_id, span_id FROM sub_up WHERE state = 1),
agent_traces AS (
  SELECT c.trace_id FROM cand c
  WHERE NOT EXISTS (SELECT 1 FROM sub_roots r WHERE r.trace_id = c.trace_id AND r.span_id = c.span_id)
  GROUP BY c.trace_id),
tools AS MATERIALIZED (
  SELECT s.id, s.trace_id, s.started_at, s.received_at FROM span s
  WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
    AND s.received_at >= @floor
    AND (sqlc.narg('from_at')::timestamptz IS NULL OR s.received_at >= sqlc.narg('from_at')::timestamptz)
    AND (sqlc.narg('to_at')::timestamptz IS NULL OR s.received_at < sqlc.narg('to_at')::timestamptz)
    AND (s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL)
    AND (sqlc.narg('agent')::text IS NULL OR s.trace_id IN (SELECT t.trace_id FROM agent_traces t))
  ORDER BY s.received_at DESC LIMIT @span_limit::bigint)
SELECT jsonb_build_object(
  'trace_id', x.trace_id, 'item_ref', x.item_ref, 'kind', x.kind, 'verifiable', x.verifiable, 'declared', x.declared,
  't', (extract(epoch FROM x.started_at) * 1000000)::float8, 'started_at', x.started_at) AS body
FROM (
  SELECT DISTINCT ON (s.trace_id, d.item_ref) s.trace_id, d.item_ref, d.kind, d.verifiable, d.declared, s.started_at
  FROM tools s
  JOIN span_document d ON d.span_id = s.id
  WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id AND NOT d.dropped
  ORDER BY s.trace_id, d.item_ref, (d.declared ->> 'ctxflow.source_id' IS NULL), s.id
  LIMIT @row_limit::bigint) x;
