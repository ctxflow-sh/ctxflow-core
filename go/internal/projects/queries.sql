-- name: ListProjects :many
-- The projects of a tenant, newest first; only one project when the caller is limited to it.
-- tenant_id stays in the predicate next to the row-level security policy.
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

-- name: LockProject :exec
-- Locks the row of a project against other changes until the transaction ends.
SELECT id
FROM project
WHERE tenant_id = @tenant_id AND id = @id
FOR NO KEY UPDATE;

-- name: LockOrganizationShared :exec
-- Share-locks the organization row: deleting the organization takes it FOR UPDATE before it marks the projects, so a
-- project created now is either marked with the rest or refused.
SELECT id FROM organization WHERE id = @tenant_id FOR SHARE;

-- name: IsOrganizationDeleted :one
-- True when the organization carries the deleted marker.
SELECT ctxflow_organization_deleted(@tenant_id::text)::boolean AS deleted;

-- name: LockByLimit :exec
-- Serializes the concurrent creators of a limit: an advisory lock held until the transaction ends.
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: CountLiveAndPending :one
-- Live projects plus those in their grace period (the row policy hides them from a select), in one statement so both
-- counts read the same snapshot: a restore or a delete that commits in between cannot be missed or counted twice.
SELECT (
    (SELECT count(*) FROM project WHERE tenant_id = @tenant_id AND deleted_at IS NULL)
    + (SELECT count(*) FROM ctxflow_pending_deletions('project', @tenant_id::text, NULL::text)
         AS d(id, name, deleted_at, purging))
)::bigint AS used;

-- name: InsertProject :one
-- A name (slug) that exists in the tenant, or a second demo project, is a unique violation.
INSERT INTO project (id, tenant_id, name, slug, kind, text_retention_days)
VALUES (@id, @tenant_id, @name, @slug, @kind, @text_retention_days)
RETURNING *;

-- name: InsertEnvironment :exec
-- An environment of a new project: created_at is given, so the environments of one project keep their order.
INSERT INTO environment (id, tenant_id, project_id, name, slug, created_at, ledger_retention_days)
VALUES (@id, @tenant_id, @project_id, @name, @slug, @created_at, @ledger_retention_days);

-- name: RenameProject :one
UPDATE project SET name = @name WHERE tenant_id = @tenant_id AND id = @id RETURNING *;

-- name: UpdateProjectSettings :one
-- Applies a patch of the text settings: a NULL argument leaves the column as it is.
UPDATE project
SET store_text = coalesce(sqlc.narg('store_text')::boolean, store_text),
    text_retention_days = coalesce(sqlc.narg('text_retention_days')::int, text_retention_days)
WHERE tenant_id = @tenant_id AND id = @id
RETURNING store_text, text_retention_days;
