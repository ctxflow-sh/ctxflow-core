-- name: ListPrompts :many
-- The prompts of a project by name, or the one with id, each with its newest version number.
SELECT p.id, p.name, p.description, p.archived_at, p.created_at,
       coalesce((SELECT max(v.version) FROM prompt_version v
                 WHERE v.tenant_id = p.tenant_id AND v.project_id = p.project_id AND v.prompt_id = p.id), 0)::int AS latest_version
FROM prompt p
WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id
  AND (sqlc.narg('id')::text IS NULL OR p.id = sqlc.narg('id'))
  AND (@include_archived::bool OR p.archived_at IS NULL)
ORDER BY p.name;

-- name: LockPrompt :one
-- One prompt, locked until the transaction ends: its writers go one at a time.
SELECT * FROM prompt WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id FOR UPDATE;

-- name: EnvironmentExists :one
-- The row policy hides a deleted environment.
SELECT EXISTS (SELECT 1 FROM environment WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id);

-- name: InsertPrompt :exec
INSERT INTO prompt (id, tenant_id, project_id, name, description)
VALUES (@id, @tenant_id, @project_id, @name, @description);

-- name: UpdatePrompt :exec
-- A null argument leaves its column as it is. An archived prompt keeps the time it was archived at.
UPDATE prompt SET
  description = coalesce(sqlc.narg('description'), description),
  archived_at = CASE
    WHEN sqlc.narg('archived')::bool IS NULL THEN archived_at
    WHEN sqlc.narg('archived')::bool THEN coalesce(archived_at, now())
  END
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: InsertVersion :one
-- The next version of a prompt. The caller holds the lock of the prompt, or has just created it.
INSERT INTO prompt_version (id, tenant_id, project_id, prompt_id, version, text, note, created_by)
SELECT @id, @tenant_id, @project_id, @prompt_id, coalesce(max(v.version), 0) + 1, @text, @note, @created_by
FROM prompt_version v WHERE v.tenant_id = @tenant_id AND v.project_id = @project_id AND v.prompt_id = @prompt_id
RETURNING *;

-- name: ListVersions :many
-- The versions of a prompt below a number, newest first.
SELECT * FROM prompt_version
WHERE tenant_id = @tenant_id AND project_id = @project_id AND prompt_id = @prompt_id AND version < @before_version
ORDER BY version DESC
LIMIT @row_limit::int;

-- name: VersionIDs :many
SELECT id, version FROM prompt_version
WHERE tenant_id = @tenant_id AND project_id = @project_id AND prompt_id = @prompt_id AND version = ANY(@versions::int[]);

-- name: LiveRollouts :many
-- The newest publication of each of the prompts in each environment of the project that has one.
SELECT p.prompt_id::text AS prompt_id, e.id AS environment_id, r.id AS rollout_id, r.created_at
FROM unnest(@prompt_ids::text[]) AS p(prompt_id)
CROSS JOIN environment e
CROSS JOIN LATERAL (
  SELECT x.id, x.created_at FROM prompt_rollout x
  WHERE x.tenant_id = @tenant_id AND x.project_id = @project_id AND x.prompt_id = p.prompt_id AND x.environment_id = e.id
  ORDER BY x.created_at DESC LIMIT 1
) r
WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id
ORDER BY p.prompt_id, e.created_at, e.id;

-- name: ListRollouts :many
-- The publications of a prompt in an environment made before a time, newest first.
SELECT * FROM prompt_rollout
WHERE tenant_id = @tenant_id AND project_id = @project_id AND prompt_id = @prompt_id AND environment_id = @environment_id
  AND created_at < @before_at
ORDER BY created_at DESC
LIMIT @row_limit::int;

-- name: ListVariants :many
-- The versions of some publications, each publication by ascending version.
SELECT rv.rollout_id, v.version, rv.weight
FROM prompt_rollout_variant rv
JOIN prompt_version v ON v.tenant_id = rv.tenant_id AND v.project_id = rv.project_id AND v.id = rv.version_id
WHERE rv.tenant_id = @tenant_id AND rv.project_id = @project_id AND rv.rollout_id = ANY(@rollout_ids::text[])
ORDER BY rv.rollout_id, v.version;

-- name: LiveTexts :many
-- What one environment serves for the prompt with a name, by ascending version. No row when the project has no such
-- prompt or the environment has nothing published. An archived prompt is served too.
SELECT r.seed, v.version, rv.weight, v.text
FROM prompt p
CROSS JOIN LATERAL (
  SELECT x.id, x.seed FROM prompt_rollout x
  WHERE x.tenant_id = p.tenant_id AND x.project_id = p.project_id AND x.prompt_id = p.id AND x.environment_id = @environment_id
  ORDER BY x.created_at DESC LIMIT 1
) r
JOIN prompt_rollout_variant rv ON rv.tenant_id = p.tenant_id AND rv.project_id = p.project_id AND rv.rollout_id = r.id
JOIN prompt_version v ON v.tenant_id = rv.tenant_id AND v.project_id = rv.project_id AND v.id = rv.version_id
WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.name = @name
ORDER BY v.version;

-- name: InsertRollout :one
-- The time of a publication is later than every earlier one of the prompt in the environment, whatever the clock says.
-- The caller holds the lock of the prompt.
INSERT INTO prompt_rollout (id, tenant_id, project_id, prompt_id, environment_id, seed, created_by, created_at)
SELECT @id, @tenant_id, @project_id, @prompt_id, @environment_id, @seed, @created_by,
       greatest(clock_timestamp(), max(r.created_at) + interval '1 microsecond')
FROM prompt_rollout r
WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.prompt_id = @prompt_id AND r.environment_id = @environment_id
RETURNING *;

-- name: InsertVariants :exec
INSERT INTO prompt_rollout_variant (rollout_id, tenant_id, project_id, version_id, weight)
-- The two arrays are read together: element n of one goes with element n of the other.
SELECT @rollout_id, @tenant_id, @project_id, unnest(@version_ids::text[]), unnest(@weights::int[]);
