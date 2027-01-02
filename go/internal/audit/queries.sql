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
