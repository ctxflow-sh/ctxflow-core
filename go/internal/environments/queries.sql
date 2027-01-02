-- name: ListProjectLive :one
-- The project when it is a live project of the tenant (the row policy hides a deleted one).
SELECT id FROM project WHERE tenant_id = @tenant_id AND id = @id;

-- name: LockProjectShared :one
-- The same, locked FOR SHARE until the end of the transaction: a concurrent soft delete of the project then waits for
-- it, or, when it came first, the row is found hidden and the answer is NOT_FOUND. Use it before inserting a child that
-- the delete would otherwise miss (the foreign key check skips row-level security).
SELECT id FROM project WHERE tenant_id = @tenant_id AND id = @id FOR SHARE;

-- name: ListEnvironments :many
-- The live environments of a project, oldest first.
SELECT * FROM environment
WHERE tenant_id = @tenant_id AND project_id = @project_id AND (sqlc.narg('only')::text IS NULL OR id = sqlc.narg('only')::text)
ORDER BY created_at, id;

-- name: ListProjectKeys :many
-- The keys of a project (the summary columns, never the hash), to derive the status of its environments.
SELECT environment_id, id, name, prefix, created_at, last_used_at, revoked_at, last_rejected_at, last_rejection_reason, replaced_by_id
FROM api_key
WHERE tenant_id = @tenant_id AND project_id = @project_id
  AND (sqlc.narg('only')::text IS NULL OR environment_id = sqlc.narg('only')::text);

-- name: InsertEnvironment :one
-- A name (slug) in use in the project is a unique violation.
INSERT INTO environment (id, tenant_id, project_id, name, slug, ledger_retention_days)
VALUES (@id, @tenant_id, @project_id, @name, @slug, @ledger_retention_days)
RETURNING *;

-- name: RenameEnvironment :one
UPDATE environment SET name = @name WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id RETURNING *;

-- name: ReadEnvironmentSettings :one
SELECT ledger_retention_days FROM environment WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;

-- name: UpdateEnvironmentSettings :one
UPDATE environment SET ledger_retention_days = @ledger_retention_days
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id
RETURNING ledger_retention_days;

-- name: ReadSignals :many
-- The newest time each signal of the environment was seen (agent turns to source reads; a signal that was never seen has no row): the time
-- is the start of the earliest agent span of the trace of the newest span that supports the signal, else the span's own
-- start. Each probe takes the newest span by receipt, which an index serves; nothing here aggregates a window.
-- Spans received before the ledger retention floor of the environment are hidden (the day boundary the ledger sweep cuts
-- at; no floor without a retention), whether or not the sweep has deleted them yet.
WITH floor AS (
  SELECT coalesce(
    (SELECT date_trunc('day', now() AT TIME ZONE 'UTC' - make_interval(days => e.ledger_retention_days)) AT TIME ZONE 'UTC'
       FROM environment e WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.id = @environment_id),
    '-infinity'::timestamptz) AS at
)
SELECT 'agent-turns'::text AS signal,
  (SELECT coalesce(
            (SELECT min(a.started_at) FROM span a
              WHERE a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= (SELECT at FROM floor) AND a.trace_id = p.trace_id AND a.turn_kind = 'agent'),
            p.started_at)
     FROM (
      (SELECT s.received_at, s.trace_id, s.started_at FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= (SELECT at FROM floor) AND (s.turn_kind = 'agent' OR s.llm_operation IS NOT NULL OR s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL) ORDER BY s.received_at DESC, s.started_at DESC LIMIT 1)
     ) p
     ORDER BY p.received_at DESC, p.started_at DESC LIMIT 1)::timestamptz AS last_seen
UNION ALL
SELECT 'identity'::text AS signal,
  (SELECT coalesce(
            (SELECT min(a.started_at) FROM span a
              WHERE a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= (SELECT at FROM floor) AND a.trace_id = p.trace_id AND a.turn_kind = 'agent'),
            p.started_at)
     FROM (
      (SELECT s.received_at, s.trace_id, s.started_at FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= (SELECT at FROM floor) AND s.conversation_key IS NOT NULL ORDER BY s.received_at DESC, s.started_at DESC LIMIT 1)
      UNION ALL
      (SELECT s.received_at, s.trace_id, s.started_at FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= (SELECT at FROM floor) AND s.end_user_ref IS NOT NULL ORDER BY s.received_at DESC, s.started_at DESC LIMIT 1)
     ) p
     ORDER BY p.received_at DESC, p.started_at DESC LIMIT 1)::timestamptz AS last_seen
UNION ALL
SELECT 'tools'::text AS signal,
  (SELECT coalesce(
            (SELECT min(a.started_at) FROM span a
              WHERE a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= (SELECT at FROM floor) AND a.trace_id = p.trace_id AND a.turn_kind = 'agent'),
            p.started_at)
     FROM (
      (SELECT s.received_at, s.trace_id, s.started_at FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= (SELECT at FROM floor) AND s.tool_kind = 'tool' ORDER BY s.received_at DESC, s.started_at DESC LIMIT 1)
      UNION ALL
      (SELECT s.received_at, s.trace_id, s.started_at FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= (SELECT at FROM floor) AND s.tool_kind = 'retrieval' AND s.tool_name <> 'retrieval' ORDER BY s.received_at DESC, s.started_at DESC LIMIT 1)
     ) p
     ORDER BY p.received_at DESC, p.started_at DESC LIMIT 1)::timestamptz AS last_seen
UNION ALL
SELECT 'retrieval-ids'::text AS signal,
  (SELECT coalesce(
            (SELECT min(a.started_at) FROM span a
              WHERE a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= (SELECT at FROM floor) AND a.trace_id = p.trace_id AND a.turn_kind = 'agent'),
            p.started_at)
     FROM (
      (SELECT s.received_at, s.trace_id, s.started_at FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= (SELECT at FROM floor) AND (s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL) AND EXISTS (SELECT 1 FROM span_document d WHERE d.span_id = s.id AND NOT d.dropped AND d.identified) ORDER BY s.received_at DESC, s.started_at DESC LIMIT 1)
     ) p
     ORDER BY p.received_at DESC, p.started_at DESC LIMIT 1)::timestamptz AS last_seen
UNION ALL
SELECT 'item-metadata'::text AS signal,
  (SELECT coalesce(
            (SELECT min(a.started_at) FROM span a
              WHERE a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= (SELECT at FROM floor) AND a.trace_id = p.trace_id AND a.turn_kind = 'agent'),
            p.started_at)
     FROM (
      (SELECT s.received_at, s.trace_id, s.started_at FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= (SELECT at FROM floor) AND (s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL) AND EXISTS (SELECT 1 FROM span_document d WHERE d.span_id = s.id AND NOT d.dropped AND d.declared IS NOT NULL AND d.declared <> '{}'::jsonb) ORDER BY s.received_at DESC, s.started_at DESC LIMIT 1)
     ) p
     ORDER BY p.received_at DESC, p.started_at DESC LIMIT 1)::timestamptz AS last_seen
UNION ALL
SELECT 'item-hash'::text AS signal,
  (SELECT coalesce(
            (SELECT min(a.started_at) FROM span a
              WHERE a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= (SELECT at FROM floor) AND a.trace_id = p.trace_id AND a.turn_kind = 'agent'),
            p.started_at)
     FROM (
      (SELECT s.received_at, s.trace_id, s.started_at FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= (SELECT at FROM floor) AND (s.tool_name IS NOT NULL OR s.tool_kind IS NOT NULL) AND EXISTS (SELECT 1 FROM span_document d WHERE d.span_id = s.id AND NOT d.dropped AND d.content_hash IS NOT NULL) ORDER BY s.received_at DESC, s.started_at DESC LIMIT 1)
     ) p
     ORDER BY p.received_at DESC, p.started_at DESC LIMIT 1)::timestamptz AS last_seen
UNION ALL
SELECT 'index-writes'::text AS signal,
  (SELECT coalesce(
            (SELECT min(a.started_at) FROM span a
              WHERE a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= (SELECT at FROM floor) AND a.trace_id = p.trace_id AND a.turn_kind = 'agent'),
            p.started_at)
     FROM (
      (SELECT s.received_at, s.trace_id, s.started_at FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= (SELECT at FROM floor) AND s.status <> 'error' AND s.step_kind = 'upsert' AND EXISTS (SELECT 1 FROM span_chunk c WHERE c.span_id = s.id AND c.chunk_id <> '') ORDER BY s.received_at DESC, s.started_at DESC LIMIT 1)
      UNION ALL
      (SELECT s.received_at, s.trace_id, s.started_at FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= (SELECT at FROM floor) AND s.status <> 'error' AND s.step_kind = 'delete' AND EXISTS (SELECT 1 FROM span_chunk c WHERE c.span_id = s.id AND c.chunk_id <> '') ORDER BY s.received_at DESC, s.started_at DESC LIMIT 1)
     ) p
     ORDER BY p.received_at DESC, p.started_at DESC LIMIT 1)::timestamptz AS last_seen
UNION ALL
SELECT 'source-reads'::text AS signal,
  (SELECT coalesce(
            (SELECT min(a.started_at) FROM span a
              WHERE a.tenant_id = @tenant_id AND a.project_id = @project_id AND a.environment_id = @environment_id AND a.received_at >= (SELECT at FROM floor) AND a.trace_id = p.trace_id AND a.turn_kind = 'agent'),
            p.started_at)
     FROM (
      (SELECT s.received_at, s.trace_id, s.started_at FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= (SELECT at FROM floor) AND s.status <> 'error' AND s.step_kind = 'parse' AND s.step_source_id <> '' AND (s.step_version_label <> '' OR s.step_version_hash <> '') ORDER BY s.received_at DESC, s.started_at DESC LIMIT 1)
      UNION ALL
      (SELECT s.received_at, s.trace_id, s.started_at FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= (SELECT at FROM floor) AND s.status <> 'error' AND s.step_kind = 'delete' AND s.step_source_id <> '' AND NOT EXISTS (SELECT 1 FROM span_chunk c WHERE c.span_id = s.id) ORDER BY s.received_at DESC, s.started_at DESC LIMIT 1)
      UNION ALL
      (SELECT s.received_at, s.trace_id, s.started_at FROM span s WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= (SELECT at FROM floor) AND s.status <> 'error' AND s.step_kind = 'data-write' AND EXISTS (SELECT 1 FROM span_artifact_ref r WHERE r.span_id = s.id AND r.artifact_kind = 'record' AND r.direction = 'output') ORDER BY s.received_at DESC, s.started_at DESC LIMIT 1)
     ) p
     ORDER BY p.received_at DESC, p.started_at DESC LIMIT 1)::timestamptz AS last_seen;

-- name: LockEnvironment :exec
-- Locks the row of an environment against other changes until the transaction ends.
SELECT id FROM environment WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id FOR NO KEY UPDATE;

-- name: GetEnvironment :one
SELECT * FROM environment WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @id;
