-- name: RecordWrites :many
-- One page of the writes of one record (the data.write spans whose output names it), newest first by (time, span row,
-- position). A write that failed changed nothing. The record is narrowed by span_artifact_ref_artifact_idx first.
SELECT se.version::text AS version, se.has_version, se.source_name::text AS writer,
       to_char(se.observed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')::text AS written_at,
       se.trace_id, se.span_id, se.observed_at::text AS at, se.id, se.pos
FROM (
  SELECT sp.id, r.position AS pos, sp.trace_id, sp.span_id,
         coalesce(nullif(sp.service_name, ''), 'pipeline') AS source_name,
         sp.obs_data_source AS data_source, coalesce(r.version_label, '') AS version, coalesce(r.version_label, '') <> '' AS has_version,
         coalesce(sp.ended_at, sp.started_at, sp.received_at) AS observed_at
  FROM span_artifact_ref r JOIN span sp ON sp.id = r.span_id
  WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
    AND r.artifact_kind = 'record' AND r.direction = 'output' AND r.artifact_ref = @source_id::text
    AND sp.step_kind = 'data-write' AND sp.obs_data_source IS NOT NULL AND sp.status <> 'error'
    AND sp.received_at >= @floor_at
    AND NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id
                      AND l.environment_id = @environment_id AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id
                      AND l.seq > sp.seq)
) se
WHERE se.data_source IS NOT DISTINCT FROM sqlc.narg('source')::text
  AND (NOT @has_after::bool OR (se.observed_at, se.id, se.pos) < ((timestamptz 'epoch' + (@after_us::bigint) * interval '1 microsecond'), @after_id::bigint, @after_pos::int))
ORDER BY se.observed_at DESC, se.id DESC, se.pos DESC
LIMIT @max_rows::int;

-- name: RecordSummary :one
-- The facts of a record over all its writes: how many, the version and time of the newest. A record with no write has
-- no newest: the aggregates are NULL, so they are coalesced and the count says there is none.
SELECT count(*)::int AS writes,
       coalesce((array_agg(se.version ORDER BY se.observed_at DESC, se.id DESC, se.pos DESC))[1], '')::text AS last_version,
       coalesce((array_agg(se.has_version ORDER BY se.observed_at DESC, se.id DESC, se.pos DESC))[1], false)::bool AS has_last_version,
       coalesce(to_char(max(se.observed_at) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'), '')::text AS last_written_at
FROM (
  SELECT sp.id, r.position AS pos, sp.obs_data_source AS data_source, coalesce(r.version_label, '') AS version, coalesce(r.version_label, '') <> '' AS has_version,
         coalesce(sp.ended_at, sp.started_at, sp.received_at) AS observed_at
  FROM span_artifact_ref r JOIN span sp ON sp.id = r.span_id
  WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
    AND r.artifact_kind = 'record' AND r.direction = 'output' AND r.artifact_ref = @source_id::text
    AND sp.step_kind = 'data-write' AND sp.obs_data_source IS NOT NULL AND sp.status <> 'error'
    AND sp.received_at >= @floor_at
    AND NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id
                      AND l.environment_id = @environment_id AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id
                      AND l.seq > sp.seq)
) se
WHERE se.data_source IS NOT DISTINCT FROM sqlc.narg('source')::text;

-- name: RecordReads :many
-- The latest tool reads of the record, newest first, with the count of all of them. A select step only passes on what
-- another call read: it is no read.
SELECT (count(*) OVER ())::int AS total, s.trace_id, s.span_id, s.tool_name, s.started_at,
       coalesce(d.declared ->> 'ctxflow.source_version', '')::text AS version, coalesce(d.declared ->> 'ctxflow.source_version', '') <> '' AS has_version
FROM span_document d JOIN span s ON s.id = d.span_id
WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id
  AND d.kind = 'record' AND NOT d.dropped AND d.item_ref = @source_id::text
  AND nullif(d.declared ->> 'ctxflow.data.source', '') IS NOT DISTINCT FROM sqlc.narg('source')::text
  AND s.tool_kind IS DISTINCT FROM 'select'
  AND s.received_at >= @floor_at
  AND NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id
                    AND l.environment_id = @environment_id AND l.trace_id = s.trace_id AND l.span_id = s.span_id
                    AND l.seq > s.seq)
ORDER BY s.started_at DESC NULLS LAST, s.seq DESC
LIMIT @max_rows::int;

-- name: SpansAround :many
-- The latest version of every span of the given traces, with the columns the page reads around a write.
SELECT DISTINCT ON (s.trace_id, s.span_id) s.trace_id, s.span_id, s.parent_span_id, s.name, s.kind, s.status,
       s.started_at, s.seq, s.step_name, s.step_kind, s.step_attempt, s.tool_name, s.service_name, s.app_protocol,
       s.app_operation, s.app_target, s.app_status_code
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.received_at >= @floor_at AND s.trace_id = ANY(@trace_ids::text[])
ORDER BY s.trace_id, s.span_id, s.seq DESC;
