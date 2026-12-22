-- name: LiveProject :one
-- The id of a live project (the row policy hides a deleted one). tenant_id stays in the predicate next to the policy.
SELECT id FROM project WHERE tenant_id = @tenant_id AND id = @id;

-- name: ListConnections :many
SELECT *
FROM llm_connection
WHERE tenant_id = @tenant_id AND project_id = @project_id
ORDER BY created_at, id;

-- name: GetConnection :one
SELECT *
FROM llm_connection
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: GetConnectionForUpdate :one
-- Locks the connection until the transaction ends: a change is checked against the row it is written to.
SELECT *
FROM llm_connection
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
FOR UPDATE;

-- name: InsertConnection :one
-- A name the project has is a unique violation.
INSERT INTO llm_connection (id, tenant_id, project_id, name, provider, base_url, secret_sealed, secret_last4, created_by)
VALUES (@id, @tenant_id, @project_id, @name, @provider, @base_url, @secret_sealed, @secret_last4, sqlc.narg('created_by'))
RETURNING *;

-- name: UpdateConnection :one
UPDATE llm_connection
SET name = @name, base_url = @base_url, secret_sealed = @secret_sealed, secret_last4 = @secret_last4
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
RETURNING *;

-- name: TouchConnection :exec
UPDATE llm_connection
SET last_used_at = now()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: DeleteConnection :execrows
DELETE FROM llm_connection
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;
