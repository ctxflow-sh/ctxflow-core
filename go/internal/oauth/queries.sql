-- name: GetClient :one
-- A client by its public id, disabled or not.
SELECT id, client_id, client_secret, client_discovery_id, COALESCE(disabled, false) AS disabled, name, redirect_uris,
       token_endpoint_auth_method, application_type, grant_types, scopes, metadata, jwks, jwks_uri, created_at, updated_at
FROM oauth_client
WHERE client_id = @client_id;

-- name: InsertClient :exec
-- Stores a client the way the oauth-provider plugin does (public clients have no secret).
INSERT INTO oauth_client (
  id, client_id, client_secret, client_discovery_id, disabled, name, uri, icon, contacts, tos, policy, software_id, software_version,
  redirect_uris, token_endpoint_auth_method, application_type, grant_types, response_types, scopes, metadata, jwks, jwks_uri, created_at, updated_at
) VALUES (
  @id, @client_id, NULL, @client_discovery_id, false, @name, @uri, @icon, @contacts, @tos, @policy, @software_id, @software_version,
  @redirect_uris, @token_endpoint_auth_method, @application_type, @grant_types, @response_types, @scopes, sqlc.narg('metadata')::jsonb, @jwks, @jwks_uri, @now, @now
)
ON CONFLICT (client_id) DO NOTHING;

-- name: UpdateClientFromDocument :exec
-- Refreshes a metadata document client from its document.
UPDATE oauth_client
SET name = @name, uri = @uri, icon = @icon, contacts = @contacts, tos = @tos, policy = @policy,
    redirect_uris = @redirect_uris, token_endpoint_auth_method = @token_endpoint_auth_method, grant_types = @grant_types,
    response_types = @response_types, scopes = @scopes, metadata = sqlc.narg('metadata')::jsonb, jwks = @jwks, jwks_uri = @jwks_uri, updated_at = @now
WHERE client_id = @client_id;

-- name: EnsureResource :exec
-- The protected resource exists once; a second call changes nothing.
INSERT INTO oauth_resource (id, identifier, name, created_at, updated_at)
VALUES (@id, @identifier, @identifier, now(), now())
ON CONFLICT (identifier) DO NOTHING;

-- name: LinkClientResource :exec
INSERT INTO oauth_client_resource (id, client_id, resource_id, created_at)
VALUES (@id, @client_id, @resource_id, now())
ON CONFLICT (client_id, resource_id) DO NOTHING;

-- name: ClientLinkedToResource :one
SELECT EXISTS (SELECT 1 FROM oauth_client_resource WHERE client_id = @client_id AND resource_id = @resource_id) AS linked;

-- name: CountDynamicClients :one
-- The clients that registered themselves through the registration endpoint (not by document, not by the CLI, not
-- the built-in one) in the window (since, until].
SELECT count(*) FROM oauth_client
WHERE client_discovery_id IS NULL
  AND (metadata->>'registration') IS DISTINCT FROM 'cli'
  AND (metadata->>'registration') IS DISTINCT FROM 'builtin'
  AND created_at > @since AND created_at <= @until;

-- name: FindConsent :one
SELECT id, scopes, resources FROM oauth_consent
WHERE user_id = @user_id AND client_id = @client_id AND reference_id IS NOT DISTINCT FROM @reference_id;

-- name: UpsertConsent :exec
-- One statement, so that simultaneous approvals cannot both insert. An existing consent keeps its id and creation time.
INSERT INTO oauth_consent (id, client_id, user_id, reference_id, resources, scopes, created_at, updated_at)
VALUES (@id, @client_id, @user_id, @reference_id, @resources, @scopes, @now, @now)
ON CONFLICT (user_id, client_id, reference_id)
DO UPDATE SET resources = EXCLUDED.resources, scopes = EXCLUDED.scopes, updated_at = EXCLUDED.updated_at;

-- name: FindLiveConsent :one
-- A consent whose client is not disabled.
SELECT c.id, c.scopes FROM oauth_consent c
JOIN oauth_client k ON k.client_id = c.client_id
WHERE c.user_id = @user_id AND c.client_id = @client_id AND c.reference_id = @reference_id AND COALESCE(k.disabled, false) = false;

-- name: LockUserKey :one
-- With LockOrganizationKey and LockClientKey: holds the rows a new refresh token refers to until the transaction ends.
SELECT id FROM "user" WHERE id = @id FOR KEY SHARE;

-- name: LockOrganizationKey :one
SELECT id FROM organization WHERE id = @id FOR KEY SHARE;

-- name: LockClientKey :one
SELECT id FROM oauth_client WHERE client_id = @client_id FOR KEY SHARE;

-- name: LockLiveConsent :one
-- FindLiveConsent, holding the consent row until the transaction ends: a revocation waits, and then also deletes what
-- the transaction stored.
SELECT c.id, c.scopes FROM oauth_consent c
JOIN oauth_client k ON k.client_id = c.client_id
WHERE c.user_id = @user_id AND c.client_id = @client_id AND c.reference_id = @reference_id AND COALESCE(k.disabled, false) = false
FOR SHARE OF c;

-- name: ListConsents :many
-- The consents of a user with their client and organization, newest first.
SELECT c.id, k.client_id, k.name, k.client_discovery_id, k.metadata, k.redirect_uris, c.reference_id AS organization_id,
       o.name AS organization_name, c.created_at,
       (SELECT max(t.created_at) FROM oauth_refresh_token t
         WHERE t.user_id = c.user_id AND t.client_id = c.client_id AND t.reference_id IS NOT DISTINCT FROM c.reference_id)::timestamptz AS last_used_at
FROM oauth_consent c
JOIN oauth_client k ON k.client_id = c.client_id
LEFT JOIN organization o ON o.id = c.reference_id
WHERE c.user_id = @user_id AND (c.reference_id IS NULL OR NOT ctxflow_organization_deleted(c.reference_id))
ORDER BY c.created_at DESC;

-- name: DeleteConsent :one
-- Deletes a consent of the user and returns its client and organization.
DELETE FROM oauth_consent WHERE id = @id AND user_id = @user_id RETURNING client_id, reference_id;

-- name: DeleteRefreshOfGrant :exec
DELETE FROM oauth_refresh_token
WHERE user_id = @user_id AND client_id = @client_id AND reference_id IS NOT DISTINCT FROM @reference_id;

-- name: FindRefresh :one
SELECT id, client_id, session_id, user_id, reference_id, authorization_code_id, resources, scopes, auth_time, created_at,
       expires_at, revoked, rotated_at, rotation_replay_response, rotation_replay_expires_at
FROM oauth_refresh_token WHERE token = @token;

-- name: InsertRefresh :exec
INSERT INTO oauth_refresh_token (id, token, client_id, session_id, user_id, reference_id, authorization_code_id, resources, scopes, auth_time, created_at, expires_at)
VALUES (@id, @token, @client_id, @session_id, @user_id, @reference_id, @authorization_code_id, @resources, @scopes, @auth_time, @now, @expires_at);

-- name: RotateRefresh :execrows
-- Marks a refresh token rotated, once: a second call changes nothing.
UPDATE oauth_refresh_token
SET revoked = @now, rotated_at = @now, rotation_replay_expires_at = @replay_until
WHERE id = @id AND revoked IS NULL;

-- name: StoreRefreshReplay :exec
UPDATE oauth_refresh_token SET rotation_replay_response = @response WHERE id = @id;

-- name: RevokeRefresh :execrows
UPDATE oauth_refresh_token SET revoked = @now WHERE id = @id AND revoked IS NULL;

-- name: DeleteRefreshFamily :exec
-- A reused or revoked token ends every refresh token of the client and user.
DELETE FROM oauth_refresh_token WHERE client_id = @client_id AND user_id = @user_id;

-- name: DeleteAccessFamily :exec
DELETE FROM oauth_access_token WHERE client_id = @client_id AND user_id = @user_id AND refresh_id IS NOT NULL;

-- name: DeleteRefreshOfCode :exec
DELETE FROM oauth_refresh_token WHERE authorization_code_id = @authorization_code_id;

-- name: DeleteAccessOfCode :exec
DELETE FROM oauth_access_token WHERE authorization_code_id = @authorization_code_id;

-- name: InsertVerification :exec
INSERT INTO verification (id, identifier, value, expires_at, created_at, updated_at)
VALUES (@id, @identifier, @value, @expires_at, @now, @now);

-- name: FindVerification :one
SELECT id, value, expires_at FROM verification WHERE identifier = @identifier;

-- name: ClaimVerification :one
-- Consumes a code: two exchanges of one code cannot both win.
DELETE FROM verification WHERE identifier = @identifier RETURNING id;

-- name: ActiveSession :one
SELECT id FROM session WHERE id = @id AND expires_at > now();

-- name: UserExists :one
SELECT EXISTS (SELECT 1 FROM "user" WHERE id = @id) AS present;

-- name: ListKeys :many
SELECT id, public_key, private_key, created_at, expires_at, alg FROM jwks ORDER BY created_at DESC;

-- name: InsertKey :exec
INSERT INTO jwks (id, public_key, private_key, created_at, alg, crv) VALUES (@id, @public_key, @private_key, now(), 'EdDSA', 'Ed25519');

-- name: FindMembership :one
SELECT m.role, ctxflow_organization_deleted(m.organization_id) AS deleted, u.email_verified
FROM member m
JOIN "user" u ON u.id = m.user_id
WHERE m.user_id = @user_id AND m.organization_id = @organization_id LIMIT 1;

-- name: CountLiveOrganizations :one
SELECT count(*) FROM member WHERE user_id = @user_id AND NOT ctxflow_organization_deleted(organization_id);

-- name: ListLiveMemberships :many
SELECT o.id, o.name, m.role FROM member m
JOIN organization o ON o.id = m.organization_id
WHERE m.user_id = @user_id AND NOT ctxflow_organization_deleted(m.organization_id)
ORDER BY o.name;

-- name: SweepVerifications :execrows
DELETE FROM verification d WHERE d.id IN (SELECT x.id FROM verification x WHERE x.expires_at < @now LIMIT @batch);

-- name: SweepRefresh :execrows
DELETE FROM oauth_refresh_token d WHERE d.id IN (SELECT x.id FROM oauth_refresh_token x WHERE x.expires_at < @cutoff LIMIT @batch);

-- name: SweepAccess :execrows
DELETE FROM oauth_access_token d WHERE d.id IN (SELECT x.id FROM oauth_access_token x WHERE x.expires_at < @now LIMIT @batch);

-- name: InsertAssertion :execrows
-- The replay guard of a private_key_jwt assertion: one row per jti; no row is written when the jti was used.
INSERT INTO oauth_client_assertion (id, expires_at) VALUES (@id, @expires_at) ON CONFLICT (id) DO NOTHING;

-- name: SweepAssertions :execrows
DELETE FROM oauth_client_assertion d WHERE d.id IN (SELECT x.id FROM oauth_client_assertion x WHERE x.expires_at < @now LIMIT @batch);

-- name: SweepIdleClients :execrows
-- Self registered clients (by document or by the registration endpoint) with no consent and no token since the cutoff.
DELETE FROM oauth_client WHERE id IN (
  SELECT k.id FROM oauth_client k
  WHERE (k.client_discovery_id IS NOT NULL OR (k.metadata->>'registration') IS DISTINCT FROM 'cli')
    AND (k.metadata->>'registration') IS DISTINCT FROM 'builtin'
    AND k.created_at < @cutoff
    AND NOT EXISTS (SELECT 1 FROM oauth_consent c WHERE c.client_id = k.client_id AND c.updated_at >= @cutoff)
    AND NOT EXISTS (SELECT 1 FROM oauth_refresh_token t WHERE t.client_id = k.client_id AND t.created_at >= @cutoff)
  LIMIT @batch);

-- name: InsertCLIClient :exec
-- A client registered by the administrator (`ctxflow oauth-client add`): PKCE required, marked `registration: cli`.
-- A confidential client has its secret stored hashed.
INSERT INTO oauth_client (
  id, client_id, client_secret, name, redirect_uris, grant_types, response_types, token_endpoint_auth_method,
  application_type, scopes, require_pkce, metadata, created_at, updated_at
) VALUES (
  @id, @client_id, sqlc.narg('client_secret'), @name, @redirect_uris, @grant_types, @response_types, @token_endpoint_auth_method,
  @application_type, @scopes, true, '{"registration":"cli"}'::jsonb, now(), now()
);

-- name: UpsertBuiltinClient :exec
-- The client the server creates itself, marked `registration: builtin`. A second call restores its definition and
-- leaves `disabled` as it is.
INSERT INTO oauth_client (
  id, client_id, disabled, name, redirect_uris, grant_types, response_types, token_endpoint_auth_method,
  application_type, scopes, require_pkce, metadata, created_at, updated_at
) VALUES (
  @id, @client_id, false, @name, @redirect_uris, @grant_types, @response_types, @token_endpoint_auth_method,
  @application_type, @scopes, true, '{"registration":"builtin"}'::jsonb, now(), now()
)
ON CONFLICT (client_id) DO UPDATE SET
  client_secret = NULL, client_discovery_id = NULL, name = EXCLUDED.name, redirect_uris = EXCLUDED.redirect_uris,
  grant_types = EXCLUDED.grant_types, response_types = EXCLUDED.response_types,
  token_endpoint_auth_method = EXCLUDED.token_endpoint_auth_method, application_type = EXCLUDED.application_type,
  scopes = EXCLUDED.scopes, require_pkce = EXCLUDED.require_pkce, metadata = EXCLUDED.metadata, updated_at = now();

-- name: ListAdminClients :many
-- Every client, oldest first, with what the command line shows.
SELECT client_id, client_discovery_id, metadata, name, COALESCE(disabled, false) AS disabled
FROM oauth_client
ORDER BY created_at, id;

-- name: SetClientDisabled :execrows
UPDATE oauth_client SET disabled = @disabled, updated_at = now() WHERE client_id = @client_id;

-- name: DeleteClient :execrows
-- Its consents and tokens go with it (cascade).
DELETE FROM oauth_client WHERE client_id = @client_id;
