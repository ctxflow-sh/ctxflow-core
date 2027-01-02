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
-- Holds the other transactions that lock the same key until this one ends.
SELECT pg_advisory_xact_lock(hashtextextended(@key::text, 0));

-- name: CountDomains :one
SELECT count(*)::bigint
FROM sso_domain
WHERE tenant_id = @tenant_id;

-- name: DomainVerifiedElsewhere :one
-- A verified domain covers its subdomains: another organization's domain, parent or child counts. A domain has only
-- letters, digits, hyphens and dots, so none is a LIKE wildcard.
SELECT EXISTS (
    SELECT 1
    FROM sso_domain
    WHERE verified_at IS NOT NULL AND tenant_id <> @tenant_id
        AND (domain = @domain::text OR @domain::text LIKE '%.' || domain OR domain LIKE '%.' || @domain::text)
);

-- name: InsertDomain :one
INSERT INTO sso_domain (tenant_id, domain, verification_token)
VALUES (@tenant_id, @domain, @verification_token)
RETURNING *;

-- name: VerifyDomain :one
-- Only the row whose token was found in DNS: one removed and added again has another token. A domain that another
-- organization verified is a unique violation.
UPDATE sso_domain
SET verified_at = now()
WHERE tenant_id = @tenant_id AND domain = @domain AND verification_token = @verification_token AND verified_at IS NULL
RETURNING *;

-- name: DeleteDomain :execrows
DELETE FROM sso_domain
WHERE tenant_id = @tenant_id AND domain = @domain;

-- name: OrganizationOfDomains :one
-- The organization, not deleted, that verified the most specific of the domains. It runs before a tenant is known.
SELECT tenant_id
FROM sso_domain
WHERE verified_at IS NOT NULL AND domain = ANY (@domains::text[]) AND NOT ctxflow_organization_deleted(tenant_id)
ORDER BY length(domain) DESC
LIMIT 1;

-- name: OrganizationCovers :one
-- Whether the organization verified one of the domains.
SELECT EXISTS (
    SELECT 1
    FROM sso_domain
    WHERE tenant_id = @tenant_id AND verified_at IS NOT NULL AND domain = ANY (@domains::text[])
);

-- name: AnyVerifiedDomain :one
SELECT EXISTS (
    SELECT 1
    FROM sso_domain
    WHERE verified_at IS NOT NULL AND NOT ctxflow_organization_deleted(tenant_id)
);

-- name: OrganizationLive :one
SELECT (NOT ctxflow_organization_deleted(id))::boolean AS live
FROM organization
WHERE id = @id;
