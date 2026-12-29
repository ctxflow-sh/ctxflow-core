-- name: ListOwnedKeys :many
-- The credentials of a kind owned by a reference (an organization or a user), newest first; never the hash.
SELECT id, name, start, reference_id, enabled, expires_at, last_request, created_at, updated_at, metadata
FROM apikey
WHERE config_id = @config_id AND reference_id = @reference_id
ORDER BY created_at DESC, id DESC;

-- name: DisableOwnedKey :one
-- Disables a credential (it stops resolving at once). Revoking twice keeps the first revocation time.
UPDATE apikey
SET enabled = false,
    updated_at = CASE WHEN enabled THEN now() ELSE updated_at END
WHERE config_id = @config_id AND reference_id = @reference_id AND id = @id
RETURNING id, name, start, reference_id, enabled, expires_at, last_request, created_at, updated_at, metadata;

-- name: InsertKey :one
-- Stores a new credential in its stored format: the hash of the secret, its first
-- characters, no per-key rate limit (the core counts requests itself) and the metadata as JSON text.
INSERT INTO apikey (
  id, config_id, name, start, reference_id, prefix, key, enabled,
  rate_limit_enabled, rate_limit_time_window, rate_limit_max, request_count,
  expires_at, created_at, updated_at, metadata
) VALUES (
  @id, @config_id, @name, @start, @reference_id, @prefix, @key_hash, true,
  false, 86400000, 10, 0,
  @expires_at, @now, @now, @metadata
)
RETURNING id, name, start, reference_id, enabled, expires_at, last_request, created_at, updated_at, metadata;

-- name: DeleteExpiredKeys :exec
-- Removes every key whose expiry has passed, of any kind.
DELETE FROM apikey WHERE expires_at IS NOT NULL AND expires_at < now();

-- name: ProjectExists :one
-- Whether the tenant has the project (the row-level security policy of the transaction applies too).
SELECT id FROM project WHERE tenant_id = @tenant_id AND id = @id;

-- name: DeleteOwnedKey :exec
-- Deletes a credential of a reference (the compensation of a failed creation); no error when it is gone.
DELETE FROM apikey WHERE config_id = @config_id AND reference_id = @reference_id AND id = @id;

-- name: FindOrganizationName :one
SELECT name FROM organization WHERE id = @id;

-- name: FindUser :one
SELECT id, name, email FROM "user" WHERE id = @id;

-- name: FindOwnedKey :one
-- The name and expiry of one credential of a kind and a reference; never the hash.
SELECT name, expires_at FROM apikey WHERE config_id = @config_id AND reference_id = @reference_id AND id = @id;

-- name: FindOAuthClientName :one
-- The name of an OAuth client by its public id.
SELECT name FROM oauth_client WHERE client_id = @client_id;

-- name: FindProjectName :one
-- The name of a project of the tenant (the row-level security policy of the transaction applies too).
SELECT name FROM project WHERE tenant_id = @tenant_id AND id = @id;
