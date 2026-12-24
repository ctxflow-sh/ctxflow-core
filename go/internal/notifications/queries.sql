-- name: ListEvents :many
-- The live events one user sees in the organization of tenant_id, or with no tenant_id outside every organization
-- (the personal ones, and the instance ones when include_shared). Newest first. An event is read or archived when that
-- happened at or after its last_at, and deleted when that happened after it was created. Each optional filter is off
-- when null; with id the answer is that one event.
SELECT n.id, n.tenant_id, n.project_id, n.environment_id, n.user_id, n.kind, n.severity, n.title, n.body, n.link,
    n.action_label, n.occurrences, n.created_at, n.last_at, n.expires_at,
    COALESCE(r.read_at >= n.last_at, false)::boolean AS is_read,
    COALESCE(r.archived_at >= n.last_at, false)::boolean AS is_archived
FROM notification n
LEFT JOIN notification_receipt r ON r.notification_id = n.id AND r.user_id = @viewer_id::text
WHERE (n.tenant_id = sqlc.narg('tenant_id') OR (sqlc.narg('tenant_id')::text IS NULL AND n.tenant_id IS NULL))
    AND (n.user_id = @viewer_id::text OR (n.user_id IS NULL AND @include_shared::boolean))
    AND (n.expires_at IS NULL OR n.expires_at > now())
    AND (r.deleted_at IS NULL OR r.deleted_at < n.created_at)
    AND (sqlc.narg('id')::text IS NULL OR n.id = sqlc.narg('id'))
    AND (sqlc.narg('severity')::text IS NULL OR n.severity = sqlc.narg('severity'))
    AND (sqlc.narg('is_read')::boolean IS NULL OR COALESCE(r.read_at >= n.last_at, false) = sqlc.narg('is_read'))
    AND (sqlc.narg('is_archived')::boolean IS NULL
        OR COALESCE(r.archived_at >= n.last_at, false) = sqlc.narg('is_archived'))
    -- After the cursor; with no after_at, from the newest.
    AND n.last_at <= COALESCE(sqlc.narg('after_at'), 'infinity'::timestamptz)
    AND (n.last_at < COALESCE(sqlc.narg('after_at'), 'infinity'::timestamptz) OR n.id > @after_id::text)
ORDER BY n.last_at DESC, n.id
LIMIT @row_limit::int;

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
