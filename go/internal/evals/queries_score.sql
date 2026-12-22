-- name: ScoringSettings :one
-- What a score write or read needs from its project, and the clock of the database. Text created before text_after is past
-- the retention of the project.
SELECT store_text, (now() - make_interval(days => text_retention_days))::timestamptz AS text_after, now()::timestamptz AS now
FROM project
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LockKeys :exec
-- Advisory locks held until the transaction ends, taken in the order of the array.
SELECT pg_advisory_xact_lock(hashtextextended(k.key, 0)) FROM unnest(@keys::text[]) AS k(key);

-- name: AnyErasurePending :one
-- True when a pending erasure request hides one of the traces.
SELECT EXISTS (
    SELECT 1 FROM end_user_erasure_trace
    WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
      AND trace_id = ANY(@trace_ids::text[])
) AS found;

-- name: CurrentScore :one
-- The current score of one target, field, source and author (at most one: score_current_uq).
SELECT *
FROM score
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND trace_id = @trace_id AND span_id = @span_id AND item_ref = @item_ref AND config_id = @config_id
  AND source = @source AND author_key = @author_key AND superseded_at IS NULL;

-- name: SupersedeScore :exec
UPDATE score SET superseded_at = clock_timestamp()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: InsertScore :one
INSERT INTO score (id, tenant_id, project_id, environment_id, config_id, trace_id, span_id, item_ref, value_num,
                   value_text, source, author_key, evaluator_run_id, comment, created_at)
VALUES (@id, @tenant_id, @project_id, @environment_id, @config_id, @trace_id, @span_id, @item_ref,
        sqlc.narg('value_num'), sqlc.narg('value_text'), @source, @author_key, sqlc.narg('evaluator_run_id'),
        sqlc.narg('comment'), clock_timestamp())
RETURNING *;

-- name: ScoreByID :one
-- A current score of the environment.
SELECT *
FROM score
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id
  AND superseded_at IS NULL;

-- name: DeleteCurrentScore :execrows
DELETE FROM score
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id AND superseded_at IS NULL;

-- name: DeleteSupersededScores :execrows
DELETE FROM score
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND trace_id = @trace_id AND span_id = @span_id AND item_ref = @item_ref AND config_id = @config_id
  AND source = @source AND author_key = @author_key AND superseded_at IS NOT NULL;

-- name: ListCurrentScores :many
-- A keyset page of the current scores, newest first. Each field gives at most one page of its own index range
-- (score_config_created_idx) and the pages are merged, so no more rows are read than the fields times the page. The
-- position is (before_at, before_id): the first page passes the end of the window and the zero uuid.
SELECT s.*
FROM score_config c
CROSS JOIN LATERAL (
    SELECT sc.*
    FROM score sc
    WHERE sc.tenant_id = @tenant_id AND sc.project_id = @project_id AND sc.environment_id = @environment_id
      AND sc.config_id = c.id AND sc.superseded_at IS NULL
      AND sc.created_at >= @from_time AND sc.created_at <= @before_at
      AND (sc.created_at < @before_at OR sc.id < @before_id)
      AND (sqlc.narg('source')::text IS NULL OR sc.source = sqlc.narg('source')::text)
      AND (sqlc.narg('author')::text IS NULL OR sc.author_key = sqlc.narg('author')::text)
      AND (sqlc.narg('min_value')::float8 IS NULL OR sc.value_num >= sqlc.narg('min_value')::float8)
      AND (sqlc.narg('max_value')::float8 IS NULL OR sc.value_num <= sqlc.narg('max_value')::float8)
      AND NOT EXISTS (
          SELECT 1 FROM end_user_erasure_trace e
          WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
            AND e.trace_id = sc.trace_id)
    ORDER BY sc.created_at DESC, sc.id DESC
    LIMIT @page_limit::int
) s
WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id
  AND (sqlc.narg('config_id')::text IS NULL OR c.id = sqlc.narg('config_id')::text)
ORDER BY s.created_at DESC, s.id DESC
LIMIT @page_limit::int;

-- name: ListTraceScores :many
-- Every current score of one trace, or every replaced one, narrowed by the trace; the reader filters and pages them.
SELECT *
FROM score
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND trace_id = @trace_id AND (superseded_at IS NOT NULL) = @superseded::boolean;

-- name: ScoreDays :many
-- Count and sum of the current scores per field, source and UTC day. Each field reads its own range of
-- score_config_created_idx, index only.
SELECT c.id AS config_id, d.source, to_char(d.day, 'YYYY-MM-DD') AS day, d.scores, d.valued, d.total
FROM score_config c
CROSS JOIN LATERAL (
    SELECT sc.source, (sc.created_at AT TIME ZONE 'UTC')::date AS day, count(*) AS scores,
           count(sc.value_num) AS valued, coalesce(sum(sc.value_num), 0)::float8 AS total
    FROM score sc
    WHERE sc.tenant_id = @tenant_id AND sc.project_id = @project_id AND sc.environment_id = @environment_id
      AND sc.config_id = c.id AND sc.superseded_at IS NULL
      AND sc.created_at >= @from_time AND sc.created_at < @to_time
      AND NOT EXISTS (
          SELECT 1 FROM end_user_erasure_trace e
          WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
            AND e.trace_id = sc.trace_id)
    GROUP BY 1, 2
) d
WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id
ORDER BY c.position, c.created_at, c.id, d.source, d.day;
