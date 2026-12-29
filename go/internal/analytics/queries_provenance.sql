-- name: ProvenanceHopSpans :many
-- The spans that name any of the artifacts (kind, ref) on one of the sides (span_artifact_ref_artifact_idx), narrowed to
-- the traces of the runs when given. One row more than the cap tells the cut; the order keeps the same part on every read.
SELECT DISTINCT s.trace_id::text AS trace_id, s.span_id::text AS span_id
FROM span_artifact_ref r JOIN span s ON s.id = r.span_id
WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
  AND s.received_at >= @received_floor
  AND (r.artifact_kind, r.artifact_ref) IN (SELECT w.k, w.f FROM jsonb_to_recordset(@pairs::jsonb) AS w(k text, f text))
  AND r.direction = ANY(@directions::text[])
  AND (NOT @has_runs::boolean OR s.trace_id IN (SELECT t.trace_id FROM span t WHERE t.tenant_id = @tenant_id
      AND t.project_id = @project_id AND t.environment_id = @environment_id AND t.received_at >= @received_floor AND t.pipeline_ref = ANY(@runs::text[])))
ORDER BY s.trace_id, s.span_id
LIMIT @row_limit::bigint;

-- name: ProvenanceIsNamed :one
-- True when some step names the artifact: an artifact no step names is in no graph.
SELECT EXISTS (SELECT 1 FROM span_artifact_ref r JOIN span s ON s.id = r.span_id WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id
  AND r.environment_id = @environment_id AND r.artifact_kind = @kind::text AND r.artifact_ref = @ref::text
  AND s.received_at >= @received_floor)::boolean AS named;

-- name: ProvenanceCall :many
-- The latest version of a span of a trace by its span ref: its row id and when it started.
SELECT to_jsonb(x)::jsonb AS body FROM (
  SELECT n.id,
    to_char(n.started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') AS started_text,
    to_char(n.started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS started_iso
  FROM span n
  WHERE n.tenant_id = @tenant_id AND n.project_id = @project_id AND n.environment_id = @environment_id
    AND n.trace_id = @trace_id::text AND n.span_ref = @span_ref::text AND n.received_at >= @received_floor
  ORDER BY n.seq DESC
  LIMIT 1) x;

-- name: ProvenanceItem :many
-- The item a call retrieved at a rank: its kind, id, hashes and the version the source declared.
SELECT to_jsonb(x)::jsonb AS body FROM (
  SELECT d.kind, d.item_ref, d.content_hash, d.text_hash, d.declared ->> 'ctxflow.source_version' AS version
  FROM span_document d JOIN span s ON s.id = d.span_id AND s.received_at >= @received_floor
  WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id
    AND d.span_id = @span_id::bigint AND d.rank = @rank::bigint AND NOT d.dropped) x;

-- name: ProvenanceArtifactVersions :many
-- The versions the steps name for an artifact, newest write first (span_artifact_ref_artifact_idx).
SELECT r.version_label, r.version_hash
FROM span_artifact_ref r JOIN span s ON s.id = r.span_id
WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
  AND r.artifact_kind = @kind::text AND r.artifact_ref = @ref::text AND s.received_at >= @received_floor
GROUP BY r.version_label, r.version_hash
ORDER BY max(COALESCE(s.ended_at, s.started_at)) DESC NULLS LAST, r.version_label NULLS LAST, r.version_hash NULLS LAST
LIMIT 500;

-- name: ProvenanceWrites :many
-- The writes and deletes of the artifacts (kind, ref): outputs of a step that did not fail, inputs of a delete step,
-- at the end of the latest version of the span, else its start.
SELECT to_jsonb(x)::jsonb AS body FROM (
  SELECT r.direction, r.artifact_kind AS kind, r.artifact_ref AS ref, r.version_label, r.version_hash, s.step_kind,
    (extract(epoch FROM COALESCE(s.ended_at, s.started_at)) * 1000000)::bigint::text AS micros,
    to_char(COALESCE(s.ended_at, s.started_at) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS iso,
    s.seq, s.span_ref, s.service_name AS service
  FROM span_artifact_ref r
  JOIN span s ON s.id = r.span_id AND s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
    AND (r.artifact_kind, r.artifact_ref) IN (SELECT w.k, w.f FROM jsonb_to_recordset(@pairs::jsonb) AS w(k text, f text))
    AND s.received_at >= @received_floor
    AND r.direction IN ('input', 'output') AND s.step_kind IS NOT NULL AND COALESCE(s.ended_at, s.started_at) IS NOT NULL
    AND (r.direction = 'input' AND s.step_kind = 'delete' OR r.direction = 'output' AND s.step_status IS DISTINCT FROM 'failed')
    AND NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id
      AND l.environment_id = @environment_id AND l.received_at >= @received_floor AND l.trace_id = s.trace_id AND l.span_id = s.span_id AND l.seq > s.seq)) x;

-- name: ProvenanceConsumers :many
-- The retrieved items that name one of the items (span_document by item id), one row per (trace, span, item) from the
-- newest version of the span that names it. The dedup comes before the cap, so the cap counts consumed items, not
-- versions; one row more than the cap tells the cut.
SELECT to_jsonb(x)::jsonb AS body FROM (
  SELECT n.trace_id, n.span_id, n.item_ref, n.doc_kind AS kind, n.content_hash, n.text_hash
  FROM (SELECT DISTINCT ON (s.trace_id, s.span_id, d.item_ref)
               s.trace_id, s.span_id, d.item_ref, d.kind AS doc_kind, d.content_hash, d.text_hash
      FROM span_document d JOIN span s ON s.id = d.span_id
      WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id
        AND s.received_at >= @received_floor AND d.item_ref = ANY(@item_refs::text[]) AND NOT d.dropped
      ORDER BY s.trace_id, s.span_id, d.item_ref, s.seq DESC, d.rank) n
  ORDER BY n.trace_id, n.span_id, n.item_ref
  LIMIT @row_limit::bigint) x;
