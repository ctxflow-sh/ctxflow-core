-- name: ListRules :many
-- The rules of a project in environments that are not deleted, oldest first, each with the start of its open episode.
SELECT sqlc.embed(r), o.started_at AS open_since
FROM alert_rule r
JOIN environment e ON e.tenant_id = r.tenant_id AND e.project_id = r.project_id AND e.id = r.environment_id AND e.deleted_at IS NULL
LEFT JOIN alert_episode o ON o.rule_id = r.id AND o.ended_at IS NULL
WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id
  AND (@environment_id::text = '' OR r.environment_id = @environment_id::text)
  AND (@id::text = '' OR r.id = @id::text)
ORDER BY r.created_at, r.id;

-- name: LockRule :one
SELECT * FROM alert_rule
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
FOR UPDATE;

-- name: LockDueRule :one
-- The rule of an evaluation, when it is still due and was not changed after it was read. Another evaluator that holds it
-- is skipped.
SELECT * FROM alert_rule
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
  AND enabled AND next_eval_at <= now() AND updated_at = @updated_at
FOR UPDATE SKIP LOCKED;

-- name: InsertRule :one
INSERT INTO alert_rule (id, tenant_id, project_id, environment_id, name, metric, stat, comparator, threshold,
    window_seconds, min_samples, severity, repeat_seconds, created_by)
VALUES (@id, @tenant_id, @project_id, @environment_id, @name, @metric, @stat, @comparator, @threshold,
    @window_seconds, @min_samples, @severity, sqlc.narg('repeat_seconds'), sqlc.narg('created_by'))
RETURNING *;

-- name: UpdateRule :exec
-- What the user changes, with the state the change resets.
UPDATE alert_rule
SET name = @name, metric = @metric, stat = @stat, comparator = @comparator, threshold = @threshold,
    window_seconds = @window_seconds, min_samples = @min_samples, severity = @severity,
    repeat_seconds = sqlc.narg('repeat_seconds'), enabled = @enabled, silenced_until = sqlc.narg('silenced_until'),
    next_eval_at = @next_eval_at, last_evaluated_at = sqlc.narg('last_evaluated_at'),
    last_outcome = sqlc.narg('last_outcome'), last_value = sqlc.narg('last_value'), ok_streak = @ok_streak,
    updated_at = now()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: SaveEvaluation :exec
UPDATE alert_rule
SET last_evaluated_at = @last_evaluated_at, last_outcome = @last_outcome::text, last_value = sqlc.narg('last_value'),
    ok_streak = @ok_streak, next_eval_at = @next_eval_at
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: PostponeRule :exec
-- A rule whose reading did not finish (slow) or failed (no outcome) is due again at next_eval_at.
UPDATE alert_rule
SET last_outcome = coalesce(sqlc.narg('last_outcome')::text, last_outcome), next_eval_at = @next_eval_at
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: DeleteRule :execrows
DELETE FROM alert_rule WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: CountOrganizationRules :one
-- Every project of the organization of the transaction.
SELECT ctxflow_alert_rule_count()::bigint AS total;

-- name: LockRuleLimit :exec
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: LiveEnvironment :one
SELECT e.name AS environment, p.name AS project
FROM environment e
JOIN project p ON p.tenant_id = e.tenant_id AND p.id = e.project_id
WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.id = @id AND e.deleted_at IS NULL;

-- name: OpenEpisode :one
SELECT * FROM alert_episode
WHERE tenant_id = @tenant_id AND project_id = @project_id AND rule_id = @rule_id AND ended_at IS NULL;

-- name: InsertEpisode :exec
INSERT INTO alert_episode (id, tenant_id, project_id, environment_id, rule_id, started_at, first_value, last_value,
    worst_value, silenced, last_sent_at)
VALUES (@id, @tenant_id, @project_id, @environment_id, @rule_id, @started_at, @first_value, @last_value, @worst_value,
    @silenced, sqlc.narg('last_sent_at'));

-- name: UpdateEpisode :exec
UPDATE alert_episode
SET ended_at = sqlc.narg('ended_at'), end_reason = sqlc.narg('end_reason'), last_value = @last_value,
    worst_value = @worst_value, last_sent_at = sqlc.narg('last_sent_at')
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: ListEpisodes :many
-- The open or the closed episodes of a project, newest first, after a position. The condition on the end of the
-- episode and the order are the ones of the indexes, so a page reads no more than it returns.
SELECT sqlc.embed(o), r.name AS rule_name
FROM alert_episode o
JOIN alert_rule r ON r.tenant_id = o.tenant_id AND r.project_id = o.project_id AND r.id = o.rule_id
JOIN environment e ON e.tenant_id = o.tenant_id AND e.project_id = o.project_id AND e.id = o.environment_id AND e.deleted_at IS NULL
WHERE o.tenant_id = @tenant_id AND o.project_id = @project_id
  AND (@environment_id::text = '' OR o.environment_id = @environment_id::text)
  AND (@rule_id::text = '' OR o.rule_id = @rule_id::text)
  AND (o.ended_at IS NULL)::integer = @open::int
  AND o.started_at <= @after_at::timestamptz AND (o.started_at < @after_at::timestamptz OR o.id > @after_id::text)
ORDER BY o.started_at DESC, o.id
LIMIT @row_limit::int;

-- name: DueRules :many
-- The due rules of every tenant (a function that crosses tenants).
SELECT d.id::text AS id, d.tenant_id::text AS tenant_id, d.environment_id::text AS environment_id
FROM ctxflow_alert_due_rules(@row_limit::int) AS d(id, tenant_id, environment_id);

-- name: RulesByID :many
SELECT * FROM alert_rule
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = ANY(@ids::text[]);

-- name: PurgeAlerts :one
SELECT ctxflow_alert_purge(@row_limit::int, @days::int)::bigint AS deleted;
