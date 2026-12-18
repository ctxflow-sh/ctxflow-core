-- name: ResolveAPIKey :one
-- Resolves the SHA-256 hash of a secret to its tenant, project and environment; no row when the key is unknown or
-- revoked. It runs before the tenant is known (ingestion), so it calls the SECURITY DEFINER function that bypasses
-- row-level security instead of reading api_key.
SELECT r.key_id::text AS key_id, r.tenant_id::text AS tenant_id, r.project_id::text AS project_id, r.environment_id::text AS environment_id
FROM ctxflow_resolve_api_key(@hash::text) AS r(key_id text, tenant_id text, project_id text, environment_id text);

-- name: RecordAPIKeyRejection :exec
-- Records a rejection through the SECURITY DEFINER function: it only updates existing rows, at most once a minute per
-- key.
SELECT ctxflow_record_api_key_rejection(@hash::text, @prefix::text);

-- name: TouchAPIKey :exec
-- Sets last_used_at of a key, at most once per minute, but at once after a rejection.
UPDATE api_key
SET last_used_at = now()
WHERE id = @id
  AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute' OR last_rejected_at > last_used_at);

-- name: GetKeyTarget :one
-- Project name, environment name and slug of the key's environment.
SELECT p.name AS project, e.name AS environment, e.slug
FROM environment e
JOIN project p ON p.tenant_id = e.tenant_id AND p.id = e.project_id
WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.id = @environment_id;

-- name: GetLastEventAt :one
-- The time of the newest event of the chain: the last row of the unique (tenant, project, environment, seq) index, one
-- index lookup whatever the size of the ledger. No row for an empty chain.
SELECT received_at
FROM evidence_event
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
ORDER BY seq DESC
LIMIT 1;
