-- name: ProjectExists :one
-- True when the project is live (the row policy hides a deleted one). tenant_id stays in the predicate next to the policy.
SELECT EXISTS (SELECT 1 FROM project WHERE tenant_id = @tenant_id AND id = @id) AS found;

-- name: ListScoreConfigs :many
-- The fields of a project in their order; the archived ones only on request.
SELECT *
FROM score_config
WHERE tenant_id = @tenant_id AND project_id = @project_id
  AND (@include_archived::boolean OR archived_at IS NULL)
ORDER BY position, created_at, id;

-- name: GetScoreConfig :one
SELECT *
FROM score_config
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: LockScoreConfigs :exec
-- Serializes the writers that add an active field to a project: an advisory lock held until the transaction ends.
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: ScoreConfigTotals :one
-- The active fields of a project, and the position after its last field, archived ones included.
SELECT count(*) FILTER (WHERE archived_at IS NULL) AS active, (coalesce(max(position), -1) + 1)::int AS next_position
FROM score_config
WHERE tenant_id = @tenant_id AND project_id = @project_id;

-- name: InsertScoreConfig :one
-- A name the project has, archived or not, is a unique violation.
INSERT INTO score_config (id, tenant_id, project_id, name, value_type, applies_to, description, position, annotatable, created_by)
VALUES (@id, @tenant_id, @project_id, @name, @value_type, @applies_to, @description, @position, @annotatable, sqlc.narg('created_by'))
RETURNING *;

-- name: UpdateScoreConfig :one
-- Applies a patch: a NULL argument leaves the column as it is. The value type and applies_to are never written.
UPDATE score_config
SET description = coalesce(sqlc.narg('description')::text, description),
    position = coalesce(sqlc.narg('position')::int, position),
    annotatable = coalesce(sqlc.narg('annotatable')::boolean, annotatable)
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
RETURNING *;

-- name: SetScoreConfigArchived :one
-- Archives or restores a field. A field that is archived already keeps its first time.
UPDATE score_config
SET archived_at = CASE WHEN @archived::boolean THEN coalesce(archived_at, now()) END
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
RETURNING *;
