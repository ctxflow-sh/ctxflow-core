-- name: ListEvents :many
-- The events one user sees in one scope, newest first. Each optional filter is off when null; with id the answer is
-- that one event.
SELECT n.id, n.tenant_id, n.project_id, n.environment_id, n.user_id, n.kind, n.severity, n.title, n.body, n.link,
    n.action_label, n.occurrences, n.created_at, n.last_at, n.expires_at,
    v.is_read::boolean AS is_read, v.is_archived::boolean AS is_archived
FROM ctxflow_notification_visible(sqlc.narg('tenant_id')::text, @viewer_id::text, @include_instance::boolean)
    AS v(id, is_read, is_archived)
JOIN notification n ON n.id = v.id::text
WHERE (sqlc.narg('id')::text IS NULL OR n.id = sqlc.narg('id'))
    AND (sqlc.narg('severity')::text IS NULL OR n.severity = sqlc.narg('severity'))
    AND (sqlc.narg('is_read')::boolean IS NULL OR v.is_read = sqlc.narg('is_read'))
    AND (sqlc.narg('is_archived')::boolean IS NULL OR v.is_archived = sqlc.narg('is_archived'))
    -- After the cursor; with no after_at, from the newest.
    AND n.last_at <= COALESCE(sqlc.narg('after_at'), 'infinity'::timestamptz)
    AND (n.last_at < COALESCE(sqlc.narg('after_at'), 'infinity'::timestamptz) OR n.id > @after_id::text)
ORDER BY n.last_at DESC, n.id
LIMIT @row_limit::int;

-- name: CountUnreadEvents :one
-- The unread events of the inbox in one scope.
SELECT count(*) AS unread, count(*) FILTER (WHERE n.severity = 'critical') AS critical
FROM ctxflow_notification_visible(sqlc.narg('tenant_id')::text, @viewer_id::text, @include_instance::boolean)
    AS v(id, is_read, is_archived)
JOIN notification n ON n.id = v.id::text
WHERE NOT v.is_read AND NOT v.is_archived;

-- name: ReadAllEvents :execrows
-- Marks read the unread events of the inbox in one scope.
INSERT INTO notification_receipt (user_id, tenant_id, notification_id, read_at)
SELECT @viewer_id::text, n.tenant_id, n.id, clock_timestamp()
FROM ctxflow_notification_visible(sqlc.narg('tenant_id')::text, @viewer_id::text, @include_instance::boolean)
    AS v(id, is_read, is_archived)
JOIN notification n ON n.id = v.id::text
WHERE NOT v.is_read AND NOT v.is_archived
ON CONFLICT (user_id, notification_id) WHERE notification_id IS NOT NULL
DO UPDATE SET read_at = excluded.read_at, updated_at = now();

-- name: ReadConditionReceipts :many
SELECT condition_key::text AS condition_key, read_at, archived_at, deleted_at
FROM notification_receipt
WHERE user_id = @viewer_id AND condition_key = ANY(@condition_keys::text[]);

-- name: EnsureReceipts :exec
-- One receipt per event id and per condition key; the ones the user already has stay.
INSERT INTO notification_receipt (user_id, tenant_id, notification_id, condition_key)
SELECT @viewer_id, sqlc.narg('tenant_id'), t.notification_id, t.condition_key
FROM (
    SELECT unnest(@notification_ids::text[]) AS notification_id, NULL::text AS condition_key
    UNION ALL
    SELECT NULL, unnest(@condition_keys::text[])
) t
ON CONFLICT DO NOTHING;

-- name: UpdateReceipts :exec
-- A null is_read or is_archived leaves that mark as it is.
UPDATE notification_receipt SET
    read_at = CASE WHEN sqlc.narg('is_read')::boolean IS NULL THEN read_at
        WHEN sqlc.narg('is_read') THEN clock_timestamp() END,
    archived_at = CASE WHEN sqlc.narg('is_archived')::boolean IS NULL THEN archived_at
        WHEN sqlc.narg('is_archived') THEN clock_timestamp() END,
    deleted_at = CASE WHEN @is_deleted::boolean THEN clock_timestamp() ELSE deleted_at END,
    updated_at = now()
WHERE user_id = @viewer_id
    AND (notification_id = ANY(@notification_ids::text[]) OR condition_key = ANY(@condition_keys::text[]));

-- name: UpsertEvent :one
-- A live row of the same scope, kind and key counts one more occurrence; a row that expired starts again as a new one.
INSERT INTO notification AS n (id, tenant_id, project_id, environment_id, user_id, kind, severity, dedup_key, title,
    body, link, action_label, params, created_at, last_at, expires_at)
VALUES (@id, NULLIF(@tenant_id::text, ''), NULLIF(@project_id::text, ''), NULLIF(@environment_id::text, ''),
    NULLIF(@user_id::text, ''), @kind, @severity, @dedup_key, @title, @body, @link, @action_label, @params,
    statement_timestamp(), statement_timestamp(), statement_timestamp() + make_interval(days => @ttl_days::int))
ON CONFLICT (kind, COALESCE(tenant_id, ''), COALESCE(project_id, ''), COALESCE(environment_id, ''),
    COALESCE(user_id, ''), dedup_key) WHERE dedup_key <> ''
DO UPDATE SET
    occurrences = CASE WHEN n.expires_at <= statement_timestamp() THEN 1 ELSE n.occurrences + 1 END,
    created_at = CASE WHEN n.expires_at <= statement_timestamp() THEN excluded.created_at ELSE n.created_at END,
    severity = excluded.severity, title = excluded.title, body = excluded.body, link = excluded.link,
    action_label = excluded.action_label, params = excluded.params, last_at = excluded.last_at,
    expires_at = excluded.expires_at, resolved_at = NULL
RETURNING id;

-- name: ResolveEvent :exec
UPDATE notification SET resolved_at = now(), expires_at = now() + make_interval(days => @ttl_days::int)
WHERE kind = @kind AND dedup_key = @dedup_key AND dedup_key <> ''
    AND COALESCE(tenant_id, '') = @tenant_id::text AND COALESCE(project_id, '') = @project_id::text
    AND COALESCE(environment_id, '') = @environment_id::text AND COALESCE(user_id, '') = @user_id::text
    AND resolved_at IS NULL AND expires_at > now();

-- name: ReadEnvironmentNames :one
SELECT p.name AS project, e.name AS environment
FROM environment e
JOIN project p ON p.tenant_id = e.tenant_id AND p.id = e.project_id
WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.id = @environment_id;

-- name: UserExists :execrows
-- Locks the key of the user, so an account deletion waits for the transaction that writes for that user.
SELECT id FROM "user" WHERE id = @id FOR KEY SHARE;
