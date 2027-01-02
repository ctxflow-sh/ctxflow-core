-- name: FindSession :one
-- The session of a cookie token with its user.
SELECT s.id, s.expires_at, s.created_at, s.updated_at, s.ip_address, s.user_agent, s.active_organization_id,
       u.id AS user_id, u.name, u.email, u.email_verified, u.image,
       u.created_at AS user_created_at, u.updated_at AS user_updated_at
FROM session s
JOIN "user" u ON u.id = s.user_id
WHERE s.token = @token;

-- name: RenewSession :execrows
-- Renews a session on read: a new expiry and the update time.
UPDATE session
SET expires_at = @expires_at, updated_at = @updated_at
WHERE token = @token;

-- name: DeleteSession :exec
DELETE FROM session WHERE token = @token;

-- name: ClearActiveOrganization :exec
-- Drops the active organization of a session, only while it still is the given one.
UPDATE session
SET active_organization_id = NULL
WHERE id = @session_id AND active_organization_id = @organization_id;

-- name: FindMembership :one
-- The role of a user in an organization and whether the organization is marked deleted.
SELECT m.role, ctxflow_organization_deleted(m.organization_id) AS deleted, u.email_verified
FROM member m
JOIN "user" u ON u.id = m.user_id
WHERE m.user_id = @user_id AND m.organization_id = @organization_id
LIMIT 1;

-- name: FindOrganizationState :one
-- Whether an organization exists (a row) and is marked deleted.
SELECT ctxflow_organization_deleted(id) AS deleted
FROM organization
WHERE id = @id;

-- name: FindKeyByHash :one
-- A key by the hash of its secret.
SELECT id, config_id, reference_id, enabled, expires_at, remaining, refill_amount, metadata
FROM apikey
WHERE key = @key_hash;

-- name: DeleteKey :exec
DELETE FROM apikey WHERE id = @id;

-- name: TouchKey :exec
-- Records the use of a key (last_request), as the api-key plugin does when it verifies one: before the
-- rate limit, so a limited request moves it too.
UPDATE apikey SET last_request = now() WHERE id = @id;

-- name: ConsumeKeyRate :execrows
-- Counts one request of a key against its rate limit in one atomic UPDATE; no row is updated when the
-- estimate would pass the maximum. Approximate sliding window over fixed windows aligned to the epoch
-- (database clock, so every worker agrees):
--   estimated = prev_count * (1 - elapsed_in_window / window) + current_count
-- request_count is the count of the window that starts at rate_window_start, rate_prev_count that of the one
-- before. A statement that took now() in a window the row has already left is accepted without counting.
UPDATE apikey
SET rate_prev_count = CASE
      WHEN apikey.rate_window_start > t.current_window THEN apikey.rate_prev_count
      WHEN apikey.rate_window_start = t.current_window THEN apikey.rate_prev_count
      WHEN apikey.rate_window_start = t.previous_window THEN apikey.request_count
      ELSE 0 END,
    request_count = CASE
      WHEN apikey.rate_window_start > t.current_window THEN apikey.request_count
      WHEN apikey.rate_window_start = t.current_window THEN apikey.request_count + 1
      ELSE 1 END,
    rate_window_start = CASE
      WHEN apikey.rate_window_start > t.current_window THEN apikey.rate_window_start
      ELSE t.current_window END,
    updated_at = now()
FROM (
  SELECT to_timestamp(floor(e.epoch / w.secs) * w.secs) AS current_window,
         to_timestamp((floor(e.epoch / w.secs) - 1) * w.secs) AS previous_window,
         (e.epoch - floor(e.epoch / w.secs) * w.secs) / w.secs AS elapsed
  FROM (SELECT extract(epoch FROM now())::float8 AS epoch) e,
       (SELECT @window_seconds::float8 AS secs) w
) t
WHERE apikey.id = @id
  AND (
    apikey.rate_window_start > t.current_window
    OR (CASE WHEN apikey.rate_window_start = t.current_window THEN apikey.rate_prev_count
             WHEN apikey.rate_window_start = t.previous_window THEN apikey.request_count
             ELSE 0 END) * (1 - t.elapsed)
       + (CASE WHEN apikey.rate_window_start = t.current_window THEN apikey.request_count ELSE 0 END)
       + 1 <= @max_requests::float8
  );

-- name: ProjectExists :one
-- Whether the tenant has the project (the row-level security policy of the transaction applies too).
SELECT id FROM project WHERE tenant_id = @tenant_id AND id = @id;

-- name: KeyExists :one
SELECT id FROM apikey WHERE id = @id;

-- name: FindUserByEmail :one
-- A user by email (stored in lower case).
SELECT id, name, email, email_verified, image, created_at, updated_at
FROM "user"
WHERE email = @email;

-- name: FindUserByID :one
SELECT id, name, email, email_verified, image, created_at, updated_at
FROM "user"
WHERE id = @id;

-- name: LockUser :one
-- FindUserByID, holding the row alone until the transaction ends.
SELECT id, name, email, email_verified, image, created_at, updated_at
FROM "user"
WHERE id = @id
FOR UPDATE;

-- name: HoldUser :one
-- FindUserByID, holding the row against LockUser until the transaction ends.
SELECT id, name, email, email_verified, image, created_at, updated_at
FROM "user"
WHERE id = @id
FOR SHARE;

-- name: FindCredentialAccount :one
-- The password account of a user.
SELECT id, password
FROM account
WHERE user_id = @user_id AND provider_id = 'credential'
LIMIT 1;

-- name: FindProviderAccount :one
-- The account of a user at a provider, by the provider's own id for it.
SELECT id, user_id
FROM account
WHERE provider_id = @provider_id AND account_id = @account_id
LIMIT 1;

-- name: InsertUser :one
INSERT INTO "user" (id, name, email, email_verified, image, created_at, updated_at)
VALUES (@id, @name, @email, @email_verified, @image, @now, @now)
RETURNING id, name, email, email_verified, image, created_at, updated_at;

-- name: InsertAccount :exec
INSERT INTO account (id, account_id, provider_id, user_id, access_token, refresh_token, id_token,
                     access_token_expires_at, scope, password, created_at, updated_at)
VALUES (@id, @account_id, @provider_id, @user_id, @access_token, @refresh_token, @id_token,
        @access_token_expires_at, @scope, @password, @now, @now);

-- name: UpdateAccountPassword :exec
UPDATE account SET password = @password, updated_at = @now WHERE id = @id;

-- name: InsertSession :one
-- A new session that starts in the organization given, else in the oldest live one of the user, if any.
INSERT INTO session (id, expires_at, token, created_at, updated_at, ip_address, user_agent, user_id, active_organization_id)
VALUES (@id, @expires_at, @token, @now, @now, @ip_address, @user_agent, @user_id,
        COALESCE(sqlc.narg('organization_id')::text,
                 (SELECT m.organization_id FROM member m
                  WHERE m.user_id = @user_id AND NOT ctxflow_organization_deleted(m.organization_id)
                  ORDER BY m.created_at ASC LIMIT 1)))
RETURNING id, active_organization_id;

-- name: DeleteSessionsOfUser :exec
DELETE FROM session WHERE user_id = @user_id;

-- name: DeleteAccountsOfUser :exec
DELETE FROM account WHERE user_id = @user_id;

-- name: DeleteConsentsOfUser :exec
DELETE FROM oauth_consent WHERE user_id = @user_id::text;

-- name: DeleteRefreshTokensOfUser :exec
DELETE FROM oauth_refresh_token WHERE user_id = @user_id;

-- name: DeleteAccessTokensOfUser :exec
DELETE FROM oauth_access_token WHERE user_id = @user_id::text;

-- name: DeleteKeysOfReference :exec
-- The keys of one kind that a user or an organization owns.
DELETE FROM apikey WHERE config_id = @config_id AND reference_id = @reference_id;

-- name: DeleteVerificationsOfValue :exec
-- The unused tokens of one kind (the prefix of their identifier) that stand for exactly this value.
DELETE FROM verification
WHERE starts_with(identifier, @prefix::text) AND value = @value;

-- name: MarkUserVerified :exec
UPDATE "user" SET email_verified = true, updated_at = @now WHERE id = @id;

-- name: AcquireSetupLock :exec
-- Serializes the first-admin setup: the lock is held until the transaction ends.
SELECT pg_advisory_xact_lock(@key::bigint);

-- name: DeleteUser :exec
-- Accounts, sessions, memberships and the rest go with the user (foreign keys).
DELETE FROM "user" WHERE id = @id;

-- name: InsertVerification :exec
INSERT INTO verification (id, identifier, value, expires_at, created_at, updated_at)
VALUES (@id, @identifier, @value, @expires_at, @now, @now);

-- name: FindVerification :one
-- The value of a verification that has not expired.
SELECT value FROM verification
WHERE identifier = @identifier AND expires_at > now()
ORDER BY created_at DESC
LIMIT 1;

-- name: ConsumeVerification :one
-- Deletes a verification and returns its value when it has not expired, atomically: one use only.
DELETE FROM verification
WHERE id = (SELECT v.id FROM verification v WHERE v.identifier = @identifier ORDER BY v.created_at DESC LIMIT 1)
RETURNING value, expires_at > now() AS live;

-- name: NoUsersYet :one
SELECT NOT EXISTS (SELECT 1 FROM "user") AS none;

-- name: HasPassword :one
SELECT EXISTS (SELECT 1 FROM account WHERE user_id = @user_id AND provider_id = 'credential' AND password IS NOT NULL) AS has;

-- name: PendingInvitationInviter :one
-- The inviter of a pending, unexpired invitation sent to an email; with an id, of that invitation.
SELECT u.email, u.email_verified
FROM invitation i
JOIN "user" u ON u.id = i.inviter_id
WHERE lower(i.email) = @email
  AND i.status = 'pending'
  AND i.expires_at > now()
  AND (sqlc.narg('id')::text IS NULL OR i.id = sqlc.narg('id'))
LIMIT 1;

-- name: AccountOrganizations :many
-- The organizations of a user that are not marked deleted, with their member and owner counts.
SELECT o.id, o.name,
       (SELECT count(*) FROM member x WHERE x.organization_id = o.id) AS members,
       (SELECT count(*) FROM member x WHERE x.organization_id = o.id AND 'owner' = ANY (string_to_array(x.role, ','))) AS owners,
       'owner' = ANY (string_to_array(m.role, ',')) AS is_owner
FROM member m
JOIN organization o ON o.id = m.organization_id
WHERE m.user_id = @user_id AND NOT ctxflow_organization_deleted(o.id)
ORDER BY o.name;

-- name: LockSignInEmail :exec
-- Holds the other sign-ins of this email with an organization's identity provider until the transaction ends.
SELECT pg_advisory_xact_lock(hashtextextended('sign-in:' || @email::text, 0));
