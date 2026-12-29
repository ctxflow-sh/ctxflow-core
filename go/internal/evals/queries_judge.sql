-- name: LockTextRules :one
-- What the judge needs from its project.
SELECT store_text FROM project WHERE tenant_id = @tenant_id AND id = @id;

-- name: InsertBuiltInEvaluator :exec
INSERT INTO evaluator (id, tenant_id, project_id, name, config_id)
VALUES (@id, @tenant_id, @project_id, @name, sqlc.narg('config_id'))
ON CONFLICT (tenant_id, project_id, name) DO NOTHING;

-- name: ListEvaluators :many
SELECT e.id, e.name, e.config_id, e.default_connection_id, e.default_model, c.value_type, c.name AS field_name, c.description AS field_description,
       c.archived_at AS field_archived_at, v.id AS version_id, v.version, v.instructions, v.created_by AS version_created_by,
       v.created_at AS version_created_at
FROM evaluator e
LEFT JOIN score_config c ON c.tenant_id = e.tenant_id AND c.project_id = e.project_id AND c.id = e.config_id
LEFT JOIN evaluator_version v ON v.id = e.current_version_id
WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.archived_at IS NULL
  AND (sqlc.narg('id')::text IS NULL OR e.id = sqlc.narg('id'))
ORDER BY c.position NULLS LAST, e.name, e.id;

-- name: LockEvaluator :one
SELECT * FROM evaluator
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id AND archived_at IS NULL
FOR UPDATE;

-- name: InsertEvaluator :one
INSERT INTO evaluator (id, tenant_id, project_id, name, config_id)
VALUES (@id, @tenant_id, @project_id, @name, @config_id)
RETURNING *;

-- name: SetEvaluatorVersion :exec
UPDATE evaluator SET current_version_id = sqlc.narg('version_id')
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: SetEvaluatorModel :exec
UPDATE evaluator SET default_connection_id = sqlc.narg('connection_id'), default_model = sqlc.narg('model')
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: SetEvaluatorField :exec
UPDATE evaluator SET config_id = @config_id
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: InsertVersion :one
-- The next version of an evaluator. The caller holds the lock of the evaluator.
INSERT INTO evaluator_version (id, tenant_id, project_id, evaluator_id, version, instructions, created_by)
SELECT @id, @tenant_id, @project_id, @evaluator_id, coalesce(max(v.version), 0) + 1, @instructions, sqlc.narg('created_by')
FROM evaluator_version v WHERE v.evaluator_id = @evaluator_id
RETURNING *;

-- name: FindBuiltInVersion :one
SELECT * FROM evaluator_version
WHERE tenant_id = @tenant_id AND project_id = @project_id AND evaluator_id = @evaluator_id
  AND created_by IS NULL AND instructions = @instructions
ORDER BY version LIMIT 1;

-- name: ListVersions :many
SELECT * FROM evaluator_version
WHERE tenant_id = @tenant_id AND project_id = @project_id AND evaluator_id = @evaluator_id
ORDER BY version DESC;

-- name: ConnectionExists :one
SELECT EXISTS (SELECT 1 FROM llm_connection WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id);

-- name: ShareConnectionURL :one
-- The address of a connection, locked against changes.
SELECT base_url FROM llm_connection WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id FOR SHARE;

-- name: TurnCandidates :many
-- One batch of the spans with agent, model or tool activity that started in the window, newest first, after a position.
-- The caller keeps the first distinct traces and stops when it has enough (index span_activity_started_idx).
SELECT s.id, s.trace_id, s.started_at
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND (s.turn_kind = 'agent' OR s.llm_operation IS NOT NULL OR s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL)
  AND s.started_at >= @from_at AND s.started_at < @to_at AND s.received_at >= @floor
  AND (s.started_at, s.id) < (@before_at::timestamptz, @before_id::bigint)
ORDER BY s.started_at DESC, s.id DESC
LIMIT @batch::int;

-- name: FilterTurnTraces :many
-- The traces among the given ones that have a turn of the agent (when one is named) and, when a field is given, no
-- current score of it.
SELECT t.trace_id::text AS trace_id
FROM unnest(@trace_ids::text[]) AS t(trace_id)
WHERE (sqlc.narg('agent')::text IS NULL OR EXISTS (
        SELECT 1 FROM span a
        WHERE a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id
          AND a.trace_id = t.trace_id AND a.received_at >= @floor
          AND a.turn_kind = 'agent' AND coalesce(a.agent_name, a.agent_key) = sqlc.narg('agent')::text))
  AND (sqlc.narg('unscored_field')::text IS NULL OR NOT EXISTS (
        SELECT 1 FROM score s
        WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
          AND s.trace_id = t.trace_id AND s.config_id = sqlc.narg('unscored_field')::text AND s.superseded_at IS NULL));

-- name: CountTurnTraces :one
-- The traces among the newest activity spans of the window, at most span_cap of them, and the spans read.
SELECT count(DISTINCT c.trace_id)::bigint AS traces, count(*)::bigint AS spans
FROM (
  SELECT s.trace_id
  FROM span s
  WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
    AND (s.turn_kind = 'agent' OR s.llm_operation IS NOT NULL OR s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL)
    AND s.started_at >= @from_at AND s.started_at < @to_at AND s.received_at >= @floor
  ORDER BY s.started_at DESC, s.id DESC
  LIMIT @span_cap::int) c;

-- name: InsertRun :exec
INSERT INTO evaluator_run (id, tenant_id, project_id, environment_id, evaluator_version_id, llm_connection_id, model,
                           filter, requested_by, created_at)
VALUES (@id, @tenant_id, @project_id, @environment_id, @evaluator_version_id, @llm_connection_id, @model, @filter,
        sqlc.narg('requested_by'), clock_timestamp());

-- name: InsertRunItems :exec
INSERT INTO evaluator_run_item (run_id, tenant_id, project_id, environment_id, trace_id)
SELECT @run_id, @tenant_id, @project_id, @environment_id, t.trace_id
FROM unnest(@trace_ids::text[]) AS t(trace_id);

-- name: ListRuns :many
-- A page of the runs of an environment, newest first, with the evaluator and the prompt of each; or one run.
SELECT r.id, r.llm_connection_id, l.name AS connection_name, r.model, r.filter, r.requested_by, r.created_at,
       r.cancel_requested_at, r.finished_at, v.id AS version_id, v.version, v.instructions, v.created_by AS version_created_by,
       v.created_at AS version_created_at, e.id AS evaluator_id, e.name AS evaluator_name, e.config_id
FROM evaluator_run r
JOIN evaluator_version v ON v.id = r.evaluator_version_id
JOIN evaluator e ON e.id = v.evaluator_id
LEFT JOIN llm_connection l ON l.id = r.llm_connection_id
WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
  AND (sqlc.narg('id')::text IS NULL OR r.id = sqlc.narg('id'))
  AND (r.created_at, r.id) < (@before_at::timestamptz, @before_id::text)
ORDER BY r.created_at DESC, r.id DESC
LIMIT @row_limit::int;

-- name: RunCounts :many
-- The turns of the runs by state and reason; the ones a pending erasure hides are left out.
SELECT i.run_id, i.status, coalesce(i.reason, '')::text AS reason, count(*)::bigint AS turns,
       coalesce(sum(i.input_tokens), 0)::bigint AS input_tokens, coalesce(sum(i.output_tokens), 0)::bigint AS output_tokens
FROM evaluator_run_item i
WHERE i.run_id = ANY(@run_ids::text[]) AND i.tenant_id = @tenant_id AND i.project_id = @project_id
  AND NOT EXISTS (
    SELECT 1 FROM end_user_erasure_trace t
    WHERE t.tenant_id = i.tenant_id AND t.project_id = i.project_id AND t.environment_id = i.environment_id
      AND t.trace_id = i.trace_id)
GROUP BY i.run_id, i.status, coalesce(i.reason, '')
ORDER BY i.run_id, i.status, reason;

-- name: ListRunItems :many
SELECT i.trace_id, i.status, i.reason, i.attempts, i.input_tokens, i.output_tokens
FROM evaluator_run_item i
WHERE i.run_id = @run_id AND i.tenant_id = @tenant_id AND i.project_id = @project_id AND i.trace_id > @after::text
  AND (sqlc.narg('status')::text IS NULL OR i.status = sqlc.narg('status')
       OR (sqlc.narg('status') = 'pending' AND i.status = 'claimed'))
  AND NOT EXISTS (
    SELECT 1 FROM end_user_erasure_trace t
    WHERE t.tenant_id = i.tenant_id AND t.project_id = i.project_id AND t.environment_id = i.environment_id
      AND t.trace_id = i.trace_id)
ORDER BY i.trace_id
LIMIT @row_limit::int;

-- name: CancelRun :exec
UPDATE evaluator_run SET cancel_requested_at = now(), finished_at = now()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id
  AND finished_at IS NULL;

-- name: HasUnfinishedRun :one
SELECT EXISTS (
  SELECT 1 FROM evaluator_run
  WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND finished_at IS NULL);

-- name: NextRun :one
-- The oldest unfinished run of the environment, with what a step needs of it.
SELECT r.id, r.llm_connection_id, r.model, v.instructions, e.id AS evaluator_id, c.id AS config_id, c.name AS field_name,
       c.description AS field_description, c.value_type, c.archived_at AS field_archived_at
FROM evaluator_run r
JOIN evaluator_version v ON v.id = r.evaluator_version_id
JOIN evaluator e ON e.id = v.evaluator_id
JOIN score_config c ON c.tenant_id = e.tenant_id AND c.project_id = e.project_id AND c.id = e.config_id
WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
  AND r.finished_at IS NULL
ORDER BY r.created_at, r.id
LIMIT 1;

-- name: ClaimItems :many
-- Reserves the next turns of a run, the ones an interrupted step had reserved included.
UPDATE evaluator_run_item i
SET status = 'claimed', attempts = i.attempts + 1
WHERE i.run_id = @run_id AND i.trace_id IN (
  SELECT p.trace_id FROM evaluator_run_item p
  WHERE p.run_id = @run_id AND p.status IN ('pending', 'claimed')
  ORDER BY p.trace_id LIMIT @batch::int)
RETURNING i.trace_id, i.attempts, coalesce(i.reason, '')::text AS reason;

-- name: StoreItem :exec
UPDATE evaluator_run_item
SET status = @status, reason = sqlc.narg('reason'), attempts = attempts - @untried,
    input_tokens = input_tokens + @input_tokens, output_tokens = output_tokens + @output_tokens
WHERE run_id = @run_id AND trace_id = @trace_id;

-- name: FailUnanswered :exec
-- A run with nothing left to try in which no turn was answered and some timed out: its timeouts take the reason that
-- makes the run a failed one.
UPDATE evaluator_run_item i SET reason = 'model_timeout'
WHERE i.run_id = @run_id AND i.status = 'failed' AND i.reason = 'timeout' AND NOT EXISTS (
  SELECT 1 FROM evaluator_run_item o
  WHERE o.run_id = i.run_id AND (o.status IN ('pending', 'claimed', 'scored')
    OR o.reason IN ('invalid_answer', 'model_refused', 'score_refused')));

-- name: FinishRunIfDone :exec
UPDATE evaluator_run r SET finished_at = now()
WHERE r.id = @id AND r.finished_at IS NULL AND (@stopped::boolean OR NOT EXISTS (
  SELECT 1 FROM evaluator_run_item i WHERE i.run_id = r.id AND i.status IN ('pending', 'claimed')));

-- name: RunOpen :one
-- Whether the run exists and has not ended.
SELECT EXISTS (
  SELECT 1 FROM evaluator_run r
  WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id AND r.id = @id
    AND r.finished_at IS NULL);
