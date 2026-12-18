-- name: ListProjects :many
-- The projects of a tenant, newest first; only one project when the caller is limited to it.
-- tenant_id stays in the predicate next to the row-level security policy, as in the TypeScript repo.
SELECT *
FROM project
WHERE tenant_id = @tenant_id
  AND (sqlc.narg('only_project_id')::text IS NULL OR id = sqlc.narg('only_project_id')::text)
ORDER BY created_at DESC, id;

-- name: GetProject :one
-- One project of the tenant.
SELECT *
FROM project
WHERE tenant_id = @tenant_id AND id = @id;
