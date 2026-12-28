-- Queries of the pipeline readers: the runs, their steps, the step lineage and the provenance walk. Every read is
-- pinned by the chain key (tenant, project, environment) and narrowed first (the window, the runs of a page, the
-- spans of the frontier) before anything is computed. `received_floor` is the retention floor of the environment.

-- name: PipelineInstrumented :one
-- True when the environment has a pipeline run or a span that names an artifact: a client with none is not instrumented.
SELECT (
  EXISTS (SELECT 1 FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
    AND s.pipeline_ref IS NOT NULL AND s.received_at >= @received_floor)
  OR EXISTS (SELECT 1 FROM span_artifact_ref r JOIN span x ON x.id = r.span_id AND x.received_at >= @received_floor
    WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id)
)::boolean AS found;

-- name: PipelineRunPage :many
-- The runs of the window newest first, by the first start of their run spans (index span_pipeline_received_idx), with
-- the filters on their aggregates: the narrowing is the window, then the page; nothing else is computed.
SELECT s.pipeline_ref::text AS pipeline_ref,
  ((COALESCE(min(s.started_at), 'epoch'::timestamptz) AT TIME ZONE 'UTC')::text || '+00')::text AS order_at
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.pipeline_ref IS NOT NULL
  AND s.received_at >= @received_floor
  AND (sqlc.narg(window_from)::timestamptz IS NULL OR s.received_at >= sqlc.narg(window_from)::timestamptz)
  AND (sqlc.narg(window_to)::timestamptz IS NULL OR s.received_at < sqlc.narg(window_to)::timestamptz)
  AND (sqlc.narg(artifact_kind)::text IS NULL OR s.pipeline_ref IN (
    SELECT a.pipeline_ref FROM span_artifact_ref r JOIN span a ON a.id = r.span_id AND a.received_at >= @received_floor
    WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
      AND r.artifact_kind = sqlc.narg(artifact_kind)::text AND r.artifact_ref = sqlc.narg(artifact_ref)::text
      AND a.pipeline_ref IS NOT NULL))
GROUP BY s.pipeline_ref
HAVING (sqlc.narg(name)::text IS NULL OR min(s.pipeline_name) = sqlc.narg(name)::text)
  AND (sqlc.narg(q_like)::text IS NULL OR min(s.pipeline_name) ILIKE sqlc.narg(q_like)::text OR s.pipeline_ref ILIKE sqlc.narg(q_like)::text)
  AND (sqlc.narg(worker)::text IS NULL OR bool_or(s.step_name IS NOT NULL AND s.service_name = sqlc.narg(worker)::text))
  AND (sqlc.narg(step)::text IS NULL OR bool_or(s.step_name IS NOT NULL AND s.step_name = sqlc.narg(step)::text))
  AND (sqlc.narg(group_name)::text IS NULL OR COALESCE(min(s.pipeline_name), '') = sqlc.narg(group_name)::text)
  AND (sqlc.narg(group_worker)::text IS NULL OR bool_or(s.step_name IS NOT NULL AND COALESCE(s.service_name, '') = sqlc.narg(group_worker)::text))
  AND (sqlc.narg(day_from)::timestamptz IS NULL
    OR (min(s.started_at) >= sqlc.narg(day_from)::timestamptz AND min(s.started_at) < sqlc.narg(day_to)::timestamptz))
  AND (NOT @want_failed::boolean
    OR count(*) FILTER (WHERE (s.step_name IS NOT NULL OR s.step_kind IS NOT NULL) AND s.status = 'error') > 0
    OR s.pipeline_ref = ANY(@unmarked_failed_runs::text[]))
  AND (NOT @has_after::boolean
    OR (COALESCE(min(s.started_at), 'epoch'::timestamptz), s.pipeline_ref) < (@after_at::timestamptz, @after_ref::text))
ORDER BY COALESCE(min(s.started_at), 'epoch'::timestamptz) DESC, s.pipeline_ref DESC
LIMIT sqlc.narg(row_limit)::bigint;

-- name: PipelineUnmarkedFailed :many
-- The runs that fail without a failed run span: a trace with a failed lineage span that carries no run mark (a worker's
-- span) in the window. An upper bound for the `failed` filter; the exact status is read after.
SELECT DISTINCT s.pipeline_ref::text AS pipeline_ref
FROM (
  SELECT DISTINCT f.trace_id FROM span f
  WHERE f.tenant_id = @tenant_id AND f.project_id = @project_id AND f.environment_id = @environment_id
    AND f.status = 'error' AND f.step_kind IS NOT NULL AND f.pipeline_ref IS NULL
    AND f.received_at >= @received_floor
    AND (sqlc.narg(window_from)::timestamptz IS NULL OR f.received_at >= sqlc.narg(window_from)::timestamptz)
    AND (sqlc.narg(window_to)::timestamptz IS NULL OR f.received_at < sqlc.narg(window_to)::timestamptz)
) t
JOIN span s ON s.trace_id = t.trace_id
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
  AND s.pipeline_ref IS NOT NULL;

-- name: PipelineRunsWithErrorEvents :many
-- The runs with a run-level error on a span received in the window: the spans in error of the window
-- (span_status_idx), then their `exception` events that carry the run id.
SELECT DISTINCT e.run::text AS run
FROM span f
CROSS JOIN LATERAL (
  SELECT ev.attributes ->> @run_attribute::text AS run FROM span_event ev
  WHERE ev.span_id = f.id AND ev.tenant_id = @tenant_id AND ev.project_id = @project_id AND ev.environment_id = @environment_id
    AND ev.name = 'exception' AND ev.attributes ->> @run_attribute::text IS NOT NULL
  LIMIT 100) e
WHERE f.tenant_id = @tenant_id AND f.project_id = @project_id AND f.environment_id = @environment_id
  AND f.status = 'error' AND f.received_at >= @received_floor
  AND (sqlc.narg(window_from)::timestamptz IS NULL OR f.received_at >= sqlc.narg(window_from)::timestamptz)
  AND (sqlc.narg(window_to)::timestamptz IS NULL OR f.received_at < sqlc.narg(window_to)::timestamptz);

-- name: PipelineRunErrors :many
-- The run-level errors of the runs: per trace of the runs, its spans in error (latest version), then their events.
SELECT to_jsonb(y)::jsonb AS body FROM (SELECT e.run::text AS run, e.exception_type AS type, e.exception_message AS message,
  (CASE WHEN e.time IS NOT NULL THEN (e.time AT TIME ZONE 'UTC')::text || '+00' END)::text AS time, f.trace_id::text AS trace_id, f.span_id::text AS span_id, f.seq::bigint AS seq
FROM unnest(@trace_ids::text[]) AS u(trace_id)
CROSS JOIN LATERAL (
  SELECT f.id, f.trace_id, f.span_id, f.seq FROM span f
  WHERE f.tenant_id = @tenant_id AND f.project_id = @project_id AND f.environment_id = @environment_id AND f.received_at >= @received_floor
    AND f.trace_id = u.trace_id AND f.status = 'error'
    AND NOT EXISTS (SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @received_floor
      AND l.trace_id = f.trace_id AND l.span_id = f.span_id AND l.seq > f.seq)
  ORDER BY f.seq
  LIMIT 1000) f
CROSS JOIN LATERAL (
  SELECT ev.attributes ->> @run_attribute::text AS run, ev.exception_type, ev.exception_message, ev.time, ev.position
  FROM span_event ev
  WHERE ev.span_id = f.id AND ev.tenant_id = @tenant_id AND ev.project_id = @project_id AND ev.environment_id = @environment_id
    AND ev.name = 'exception' AND ev.attributes ->> @run_attribute::text IS NOT NULL
    AND ev.attributes ->> @run_attribute::text = ANY(@runs::text[])
  LIMIT 100) e
ORDER BY e.time NULLS LAST, f.span_id, e.position) y;

-- name: PipelineTracesOfRuns :many
-- The traces that hold a span of the runs (span_pipeline_idx).
SELECT DISTINCT t.trace_id::text AS trace_id FROM span t
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id AND t.received_at >= @received_floor
  AND t.pipeline_ref = ANY(@runs::text[]);

-- name: PipelineRunNames :many
-- The names of the runs: the smallest name any of their run spans gives (one probe of span_pipeline_idx per run).
SELECT s.pipeline_ref::text AS pipeline_ref, min(s.pipeline_name)::text AS name FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
  AND s.pipeline_ref = ANY(@runs::text[]) AND s.pipeline_name IS NOT NULL
GROUP BY s.pipeline_ref;

-- name: PipelineRunChildren :many
-- The child runs of a run (span_pipeline_parent_idx), oldest first.
SELECT s.pipeline_ref::text AS pipeline_ref FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
  AND s.pipeline_parent_ref = ANY(@parents::text[]) AND s.pipeline_ref IS NOT NULL AND NOT (s.pipeline_ref = ANY(@exclude::text[]))
GROUP BY s.pipeline_ref
ORDER BY min(s.started_at) NULLS LAST, s.pipeline_ref
LIMIT @row_limit::bigint;

-- name: PipelineRunKnown :one
-- True when the environment has a run span of the run.
SELECT EXISTS (SELECT 1 FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
  AND s.pipeline_ref = @run_ref::text)::boolean AS known;

-- name: PipelineFacetNames :many
SELECT DISTINCT s.pipeline_name::text AS value FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
  AND s.pipeline_ref IS NOT NULL AND s.pipeline_name IS NOT NULL ORDER BY 1 LIMIT @row_limit::bigint;

-- name: PipelineFacetWorkers :many
SELECT DISTINCT s.service_name::text AS value FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
  AND s.pipeline_ref IS NOT NULL AND s.step_name IS NOT NULL AND s.service_name IS NOT NULL ORDER BY 1 LIMIT @row_limit::bigint;

-- name: PipelineFacetSteps :many
SELECT DISTINCT s.step_name::text AS value FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
  AND s.pipeline_ref IS NOT NULL AND s.step_name IS NOT NULL ORDER BY 1 LIMIT @row_limit::bigint;

-- name: PipelineFacetKinds :many
SELECT DISTINCT r.artifact_kind::text AS value FROM span_artifact_ref r JOIN span x ON x.id = r.span_id AND x.received_at >= @received_floor
WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
  AND r.artifact_kind <> '' ORDER BY 1 LIMIT @row_limit::bigint;

-- name: PipelineRunOfTraces :many
-- The distinct run marks of the latest version of the spans of each trace: one probe of span_identity_idx per trace.
SELECT u.trace_id::text AS trace_id, array_agg(DISTINCT v.pipeline_ref)::text[] AS refs
FROM unnest(@trace_ids::text[]) AS u(trace_id)
CROSS JOIN LATERAL (
  SELECT latest.pipeline_ref FROM (
    SELECT DISTINCT ON (s.span_id) s.pipeline_ref FROM span s
    WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor AND s.trace_id = u.trace_id
    ORDER BY s.span_id, s.seq DESC NULLS LAST) latest
  WHERE latest.pipeline_ref IS NOT NULL) v
GROUP BY u.trace_id;

-- name: StepArtifactRefs :many
-- The artifacts named by the span rows (span.id), one read by span id.
SELECT r.span_id::bigint AS span_id, r.direction::text AS direction, r.position::int AS position, r.artifact_kind::text AS artifact_kind,
  r.artifact_ref::text AS artifact_ref, r.version_label, r.version_hash
FROM span_artifact_ref r
WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
  AND r.span_id = ANY(@span_ids::bigint[])
ORDER BY r.span_id, r.direction, r.position;

-- name: StepArtifactPairs :many
SELECT p.span_id::bigint AS span_id, p.input_position::int AS input_position, p.output_position::int AS output_position
FROM span_artifact_pair p
WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
  AND p.span_id = ANY(@span_ids::bigint[]);

-- name: PipelineRunHeads :many
-- The name and first start of the runs, from the latest versions of their run spans (span_pipeline_idx): the two
-- facts of StepRowsOfRuns that a grouping by name needs. COLLATE "C": the smallest name is the smallest by bytes.
SELECT s.pipeline_ref::text AS pipeline_ref, COALESCE(min(s.pipeline_name COLLATE "C"), '')::text AS name,
  COALESCE(to_char(min(s.started_at) AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'), '')::text AS started_iso
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.pipeline_ref = ANY(@runs::text[]) AND s.received_at >= @received_floor
  AND NOT EXISTS (SELECT 1 FROM span n WHERE n.tenant_id = s.tenant_id AND n.project_id = s.project_id
    AND n.environment_id = s.environment_id AND n.trace_id = s.trace_id AND n.span_id = s.span_id AND n.seq > s.seq)
GROUP BY s.pipeline_ref;

-- name: StepRowsOfRuns :many
-- The latest versions of the run spans of the runs (span_pipeline_idx), as step rows: the run spans of a run page.
SELECT to_jsonb(r)::jsonb AS body FROM (
  SELECT DISTINCT ON (n.trace_id, n.span_id)
    n.id, n.seq, n.trace_id, n.span_id, n.span_ref, n.trace_ref, n.parent_span_id, n.name, n.service_name,
    n.status, COALESCE(n.step_name, n.name) AS step_name, n.step_attempt, n.step_kind, n.step_derivation,
    n.pipeline_ref, n.pipeline_name, n.pipeline_parent_ref,
    ((n.started_at AT TIME ZONE 'UTC')::text || '+00') AS started_text,
    ((n.ended_at AT TIME ZONE 'UTC')::text || '+00') AS ended_text,
    to_char(n.started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS started_iso,
    to_char(n.ended_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS ended_iso,
    n.step_source_id, n.step_version_label, n.step_version_hash, n.step_chunker_version, n.step_embed_model, n.step_id_mode,
    n.step_name IS NOT NULL AS is_step
  FROM (SELECT * FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
      AND s.pipeline_ref = ANY(@runs::text[]) AND s.received_at >= @received_floor
        AND NOT EXISTS (SELECT 1 FROM span n WHERE n.tenant_id = s.tenant_id AND n.project_id = s.project_id
        AND n.environment_id = s.environment_id AND n.trace_id = s.trace_id AND n.span_id = s.span_id AND n.seq > s.seq)) n
  ORDER BY n.trace_id, n.span_id, n.seq DESC
) r
ORDER BY r.trace_id, r.span_id;

-- name: StepRowsUnmarkedOfRuns :many
-- The lineage spans (`ingest.*`, `data.write`) of the traces of the runs that carry no run mark (a worker's spans).
SELECT to_jsonb(r)::jsonb AS body FROM (
  SELECT DISTINCT ON (n.trace_id, n.span_id)
    n.id, n.seq, n.trace_id, n.span_id, n.span_ref, n.trace_ref, n.parent_span_id, n.name, n.service_name,
    n.status, COALESCE(n.step_name, n.name) AS step_name, n.step_attempt, n.step_kind, n.step_derivation,
    n.pipeline_ref, n.pipeline_name, n.pipeline_parent_ref,
    ((n.started_at AT TIME ZONE 'UTC')::text || '+00') AS started_text,
    ((n.ended_at AT TIME ZONE 'UTC')::text || '+00') AS ended_text,
    to_char(n.started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS started_iso,
    to_char(n.ended_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS ended_iso,
    n.step_source_id, n.step_version_label, n.step_version_hash, n.step_chunker_version, n.step_embed_model, n.step_id_mode,
    n.step_name IS NOT NULL AS is_step
  FROM (SELECT * FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
      AND s.trace_id IN (SELECT t.trace_id FROM span t WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id
          AND t.environment_id = @environment_id AND t.received_at >= @received_floor AND t.pipeline_ref = ANY(@runs::text[]))
        AND s.pipeline_ref IS NULL AND s.step_kind IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM span n WHERE n.tenant_id = s.tenant_id AND n.project_id = s.project_id
        AND n.environment_id = s.environment_id AND n.trace_id = s.trace_id AND n.span_id = s.span_id AND n.seq > s.seq)) n
  ORDER BY n.trace_id, n.span_id, n.seq DESC
) r
ORDER BY r.trace_id, r.span_id;

-- name: StepRowsOfSpans :many
-- The latest versions of the spans of the traces and span ids given (the spans of a hop of the provenance walk).
SELECT to_jsonb(r)::jsonb AS body FROM (
  SELECT DISTINCT ON (n.trace_id, n.span_id)
    n.id, n.seq, n.trace_id, n.span_id, n.span_ref, n.trace_ref, n.parent_span_id, n.name, n.service_name,
    n.status, COALESCE(n.step_name, n.name) AS step_name, n.step_attempt, n.step_kind, n.step_derivation,
    n.pipeline_ref, n.pipeline_name, n.pipeline_parent_ref,
    ((n.started_at AT TIME ZONE 'UTC')::text || '+00') AS started_text,
    ((n.ended_at AT TIME ZONE 'UTC')::text || '+00') AS ended_text,
    to_char(n.started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS started_iso,
    to_char(n.ended_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS ended_iso,
    n.step_source_id, n.step_version_label, n.step_version_hash, n.step_chunker_version, n.step_embed_model, n.step_id_mode,
    n.step_name IS NOT NULL AS is_step
  FROM (SELECT * FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
      AND s.trace_id = ANY(@trace_ids::text[]) AND s.span_id = ANY(@span_ids::text[])) n
  ORDER BY n.trace_id, n.span_id, n.seq DESC
) r
ORDER BY r.trace_id, r.span_id;

-- name: StepUnitsInScope :many
-- The steps and lineage spans of the traces of the runs and of the given traces (a worker's spans carry no mark).
SELECT to_jsonb(r)::jsonb AS body FROM (
  SELECT DISTINCT ON (n.trace_id, n.span_id)
    n.id, n.seq, n.trace_id, n.span_id, n.span_ref, n.trace_ref, n.parent_span_id, n.name, n.service_name,
    n.status, COALESCE(n.step_name, n.name) AS step_name, n.step_attempt, n.step_kind, n.step_derivation,
    n.pipeline_ref, n.pipeline_name, n.pipeline_parent_ref,
    ((n.started_at AT TIME ZONE 'UTC')::text || '+00') AS started_text,
    ((n.ended_at AT TIME ZONE 'UTC')::text || '+00') AS ended_text,
    to_char(n.started_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS started_iso,
    to_char(n.ended_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"') AS ended_iso,
    n.step_source_id, n.step_version_label, n.step_version_hash, n.step_chunker_version, n.step_embed_model, n.step_id_mode,
    n.step_name IS NOT NULL AS is_step
  FROM (SELECT * FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
      AND ((@has_runs::boolean AND s.trace_id IN (SELECT t.trace_id FROM span t WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id
          AND t.environment_id = @environment_id AND t.received_at >= @received_floor AND t.pipeline_ref = ANY(@runs::text[])))
         OR s.trace_id = ANY(@trace_ids::text[]))
        AND (s.step_name IS NOT NULL OR s.step_kind IS NOT NULL)) n
  ORDER BY n.trace_id, n.span_id, n.seq DESC
) r
ORDER BY r.trace_id, r.span_id;
