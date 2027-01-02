-- name: GetConnection :one
SELECT *
FROM sso_connection
WHERE tenant_id = @tenant_id;

-- name: UpsertConnection :one
INSERT INTO sso_connection (tenant_id, issuer, client_id, client_secret_sealed, client_secret_last4, default_role, enabled)
VALUES (@tenant_id, @issuer, @client_id, @client_secret_sealed, @client_secret_last4, @default_role, @enabled)
ON CONFLICT (tenant_id) DO UPDATE
SET issuer = excluded.issuer, client_id = excluded.client_id, client_secret_sealed = excluded.client_secret_sealed,
    client_secret_last4 = excluded.client_secret_last4, default_role = excluded.default_role, enabled = excluded.enabled,
    updated_at = now()
RETURNING *;

-- name: UpdateConnectionKeepSecret :one
-- No row when the organization has no connection with this issuer and client id: the stored secret is theirs only.
UPDATE sso_connection
SET issuer = @issuer, default_role = @default_role, enabled = @enabled, updated_at = now()
WHERE tenant_id = @tenant_id AND rtrim(issuer, '/') = rtrim(@issuer, '/') AND client_id = @client_id
RETURNING *;

-- name: DeleteConnection :execrows
DELETE FROM sso_connection
WHERE tenant_id = @tenant_id;

-- name: ListDomains :many
SELECT *
FROM sso_domain
WHERE tenant_id = @tenant_id
ORDER BY created_at, domain;

-- name: GetDomain :one
SELECT *
FROM sso_domain
WHERE tenant_id = @tenant_id AND domain = @domain;

-- name: LockDomains :exec
-- Holds the other additions of the organization until the transaction ends, so that the count stays true.
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: CountDomains :one
SELECT count(*)::bigint
FROM sso_domain
WHERE tenant_id = @tenant_id;

-- name: DomainVerifiedElsewhere :one
SELECT EXISTS (
    SELECT 1
    FROM sso_domain
    WHERE domain = @domain AND verified_at IS NOT NULL AND tenant_id <> @tenant_id
);

-- name: InsertDomain :one
INSERT INTO sso_domain (tenant_id, domain, verification_token)
VALUES (@tenant_id, @domain, @verification_token)
RETURNING *;

-- name: VerifyDomain :one
-- A domain that another organization verified is a unique violation.
UPDATE sso_domain
SET verified_at = now()
WHERE tenant_id = @tenant_id AND domain = @domain AND verified_at IS NULL
RETURNING *;

-- name: DeleteDomain :execrows
DELETE FROM sso_domain
WHERE tenant_id = @tenant_id AND domain = @domain;
