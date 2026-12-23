-- name: InsertExecution :one
-- Starts an execution unless one of the kind and scope is queued or running (the unique index of active executions):
-- then it inserts nothing and returns no row.
INSERT INTO job_execution (id, kind, tenant_id, project_id, environment_id, input, phase_count, requested_by)
VALUES (@id, @kind, sqlc.narg('tenant_id'), sqlc.narg('project_id'), sqlc.narg('environment_id'), @input, @phase_count::bigint, sqlc.narg('requested_by'))
ON CONFLICT DO NOTHING
RETURNING id;

-- name: GetExecution :one
-- One execution by id. The caller checks that it belongs to the scope it asked for (row-level security already hides
-- the executions of other tenants).
SELECT * FROM job_execution WHERE id = @id;

-- name: GetActiveExecution :one
-- The queued or running execution of a kind in a scope (empty strings for the parts a scope does not have): the
-- expressions are those of the unique index of active executions, so it is one index probe.
SELECT * FROM job_execution
WHERE kind = @kind
  AND COALESCE(tenant_id, '') = @tenant_id::text
  AND COALESCE(project_id, '') = @project_id::text
  AND COALESCE(environment_id, '') = @environment_id::text
  AND status IN ('queued', 'running');

-- name: LockExecution :one
-- The step of a queued job locks the execution it works on, in the transaction that holds the lock of the queue row.
SELECT * FROM job_execution WHERE id = @id FOR UPDATE;

-- name: ListEnvironmentExecutions :many
-- The executions of one environment, newest first, from the scope index (equality on the three ids). A kind filter is
-- optional.
SELECT * FROM job_execution
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND (sqlc.narg('kind')::text IS NULL OR kind = sqlc.narg('kind'))
ORDER BY requested_at DESC, id DESC
LIMIT @row_limit::bigint;

-- name: ListInstanceExecutions :many
-- The executions of the instance (no tenant), newest first, from the scope index (IS NULL on the three ids). A kind
-- filter is optional.
SELECT * FROM job_execution
WHERE tenant_id IS NULL AND project_id IS NULL AND environment_id IS NULL
  AND (sqlc.narg('kind')::text IS NULL OR kind = sqlc.narg('kind'))
ORDER BY requested_at DESC, id DESC
LIMIT @row_limit::bigint;

-- name: StoreProgress :exec
-- What a step leaves in the execution: its cursor, its phase and progress, and the heartbeat. A step that did not finish
-- keeps the execution running with the cursor of the next step; the last step closes it with the result. attempts goes
-- back to zero (the attempts of the current step).
UPDATE job_execution
SET status = CASE WHEN @final::boolean THEN 'succeeded' ELSE 'running' END,
    cursor = @cursor, result = @result, phase = sqlc.narg('phase'), phase_index = @phase_index::bigint,
    phase_count = @phase_count::bigint, done = @done, total = sqlc.narg('total'), note = sqlc.narg('note'),
    attempts = 0, error = NULL, started_at = COALESCE(started_at, now()), heartbeat_at = now(),
    finished_at = CASE WHEN @final::boolean THEN now() END
WHERE id = @id;

-- name: RecordFailure :exec
-- A step failed. With final set the execution is over (failed); otherwise it stays running for the retry.
UPDATE job_execution
SET status = CASE WHEN @final::boolean THEN 'failed' ELSE 'running' END,
    attempts = @attempts::bigint, error = @error,
    started_at = COALESCE(started_at, now()), heartbeat_at = now(),
    finished_at = CASE WHEN @final::boolean THEN now() ELSE NULL END
WHERE id = @id;

-- name: ExecutionScope :one
-- The tenant, project and environment of an execution, from its id alone (a function that crosses tenants). A part
-- that is not set is the empty string.
SELECT coalesce(s.tenant_id, '')::text AS tenant_id, coalesce(s.project_id, '')::text AS project_id, coalesce(s.environment_id, '')::text AS environment_id
FROM ctxflow_job_execution_scope(@id::text) AS s(tenant_id, project_id, environment_id);

-- name: TrimExecutions :one
-- Deletes up to row_limit finished executions older than the given days, except the latest of each kind and scope.
SELECT ctxflow_job_execution_trim((@days::bigint)::integer, (@row_limit::bigint)::integer)::bigint AS deleted;

-- name: NextQueuedRun :one
-- The earliest time a queued step is due; no row when the queue is empty.
SELECT run_at FROM gue_jobs WHERE queue = ANY(@queues::text[]) ORDER BY run_at LIMIT 1;

-- name: ClaimStep :one
-- A step with external work reserves the execution for the length of that work, and renews the reservation while it
-- runs. The returned heartbeat identifies the claim: whoever claims, advances or fails the execution afterwards changes
-- it. The error of the attempt before is cleared: no retry is waiting while the claim is held.
UPDATE job_execution
SET status = 'running', total = COALESCE(sqlc.narg('total'), total), error = NULL,
    started_at = COALESCE(started_at, now()), heartbeat_at = clock_timestamp()
WHERE id = @id
RETURNING heartbeat_at;

-- name: MarkQueuedStep :exec
-- Sets the failures outside the step that a queue row counts (see maxQueueAttempts).
UPDATE gue_jobs SET error_count = (@error_count::bigint)::integer, last_error = sqlc.narg('last_error') WHERE job_id = @job_id;

-- name: ReleaseQueuedStep :exec
-- Gives back the queue row of a step whose external work was interrupted: it is due again at once.
UPDATE gue_jobs SET run_at = @run_at, error_count = (@error_count::bigint)::integer, last_error = NULL WHERE job_id = @job_id;

-- name: DeleteQueuedStep :execrows
-- Removes the queue row that covers external work, in the transaction that saves its result.
DELETE FROM gue_jobs WHERE job_id = @job_id;

-- name: NextClaimExpiry :one
-- The earliest due time of a queued step that covers external work (by its priority, which the queue never rewrites);
-- no row when there is none.
SELECT run_at FROM gue_jobs WHERE queue = ANY(@queues::text[]) AND priority = (@priority::bigint)::smallint ORDER BY run_at LIMIT 1;
