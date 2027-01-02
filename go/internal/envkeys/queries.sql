-- name: ListKeys :many
-- The keys of an environment, newest first: the summary columns, never the hash.
SELECT id, name, prefix, created_at, last_used_at, revoked_at, last_rejected_at, last_rejection_reason, replaced_by_id
FROM api_key
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
ORDER BY created_at DESC;

-- name: EnvironmentExists :one
-- True when the project has a live environment with that id.
SELECT EXISTS (
    SELECT 1 FROM environment WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @environment_id
) AS found;

-- name: InsertKey :one
-- Only the hash of the secret is stored.
INSERT INTO api_key (id, tenant_id, project_id, environment_id, name, created_by, prefix, hash)
VALUES (@id, @tenant_id, @project_id, @environment_id, @name, @created_by, @prefix, @hash)
RETURNING id, name, prefix, created_at, last_used_at, revoked_at, last_rejected_at, last_rejection_reason, replaced_by_id;

-- name: RevokeKey :one
-- Revokes an active key; no row when there is none with that id in the environment.
UPDATE api_key SET revoked_at = now()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id AND revoked_at IS NULL
RETURNING id, name, prefix, created_at, last_used_at, revoked_at, last_rejected_at, last_rejection_reason, replaced_by_id;

-- name: UnlinkReplaced :exec
-- The live keys that the revoked key replaced are unlinked, so they can be rotated again.
UPDATE api_key SET replaced_by_id = NULL
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND replaced_by_id = @replaced_by_id AND revoked_at IS NULL;

-- name: LockForRotation :one
-- Locks a key FOR UPDATE (two rotations at once cannot both link it) and reads its state.
SELECT revoked_at, replaced_by_id
FROM api_key
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id
FOR UPDATE;

-- name: LinkReplacement :exec
-- Links an unreplaced key to its replacement.
UPDATE api_key SET replaced_by_id = @replaced_by_id
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id AND replaced_by_id IS NULL;

-- name: DeleteKey :exec
-- Deletes a key that was never handed out (the compensation of a failed creation); no error when it is gone.
DELETE FROM api_key
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id;

-- name: GetKeyName :one
-- The name and public prefix of a key of the environment.
SELECT name, prefix FROM api_key
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND id = @id;
