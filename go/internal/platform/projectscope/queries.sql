-- name: LiveProject :one
-- The id of a live project (the row policy hides a deleted one). tenant_id stays in the predicate next to the policy.
SELECT id FROM project WHERE tenant_id = @tenant_id AND id = @id;
