-- name: InsertEvent :execrows
-- One row of the trail. No row when the organization is not there: the caller fails the change.
INSERT INTO audit_event (id, tenant_id, project_id, environment_id, actor_kind, actor_id, actor_label, action,
  target_type, target_id, target_label, changes)
SELECT @id, o.id, sqlc.narg('project_id'), sqlc.narg('environment_id'), @actor_kind, sqlc.narg('actor_id'), @actor_label,
  @action, @target_type, @target_id, sqlc.narg('target_label'), @changes
FROM organization o
WHERE o.id = @tenant_id;

-- name: ActorEmail :one
SELECT email FROM "user" WHERE id = @id;

-- name: ActorKeyName :one
SELECT coalesce(name, '')::text AS name FROM apikey WHERE id = @id;

-- name: NextTenant :one
SELECT coalesce(ctxflow_audit_next_tenant(@after::text), '')::text AS tenant_id;

-- name: PurgeEvents :one
SELECT ctxflow_audit_purge(@tenant_id::text, @days::int, @row_limit::int)::bigint AS deleted;

-- name: CurrentNames :many
-- The current names of the projects and environments a page of the trail names (their ids never collide). A
-- soft-deleted one keeps its name while it can be restored (the row policy hides it, so it comes from
-- ctxflow_pending_deletions); a purged one is not returned.
SELECT id, name FROM project p WHERE p.tenant_id = @tenant_id AND p.id = ANY(@project_ids::text[])
UNION ALL
SELECT id, name FROM environment e WHERE e.tenant_id = @tenant_id AND e.id = ANY(@environment_ids::text[])
UNION ALL
SELECT d.id::text, d.name::text
FROM ctxflow_pending_deletions('project', @tenant_id::text, NULL::text) AS d(id, name, deleted_at, purging)
WHERE d.id = ANY(@project_ids::text[])
UNION ALL
SELECT d.id::text, d.name::text
FROM (SELECT DISTINCT unnest(@project_ids::text[]) AS id) AS of_project
CROSS JOIN LATERAL ctxflow_pending_deletions('environment', @tenant_id::text, of_project.id)
  AS d(id, name, deleted_at, purging)
WHERE d.id = ANY(@environment_ids::text[]);
