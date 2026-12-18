-- name: FindSession :one
-- The session of a cookie token with its user, as better-auth reads it.
SELECT s.id, s.expires_at, s.active_organization_id, u.id AS user_id, u.email, u.email_verified
FROM session s
JOIN "user" u ON u.id = s.user_id
WHERE s.token = @token;

-- name: RenewSession :execrows
-- Renews a session on read, like better-auth: a new expiry and the update time.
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
SELECT role, ctxflow_organization_deleted(organization_id) AS deleted
FROM member
WHERE user_id = @user_id AND organization_id = @organization_id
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

-- name: ConsumeKeyRate :execrows
-- Counts one request of a key against its rate limit and records its use (last_request, updated_at, as the
-- api-key plugin does when it verifies one), in one atomic UPDATE; no row is updated when the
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
    last_request = now(),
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
