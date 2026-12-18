-- name: FindLiveDemo :one
-- The live demo project of the tenant (at most one).
SELECT id FROM project WHERE tenant_id = @tenant_id AND kind = 'demo' AND deleted_at IS NULL;

-- name: FindLiveEnvironmentBySlug :one
-- The live environment of a project with that slug.
SELECT id FROM environment
WHERE tenant_id = @tenant_id AND project_id = @project_id AND slug = @slug AND deleted_at IS NULL;
