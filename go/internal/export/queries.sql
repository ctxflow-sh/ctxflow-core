-- name: FindProject :one
-- The project of the tenant (id, name, slug).
SELECT id, name, slug FROM project WHERE tenant_id = @tenant_id AND id = @id;

-- name: ListEnvironments :many
-- The live environments of a project, oldest first.
SELECT id, name FROM environment
WHERE tenant_id = @tenant_id AND project_id = @project_id
ORDER BY created_at, id;

-- name: MaxSeq :one
-- The highest ledger seq of an environment (0 when it has no events): the cut of the export.
SELECT COALESCE(max(seq), 0)::bigint AS seq FROM evidence_event
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id;

-- name: HiddenTraces :many
-- The traces of a pending end-user erasure among the given ones, with the time of the request.
SELECT t.trace_id, e.requested_at
FROM end_user_erasure_trace t
JOIN end_user_erasure e ON e.id = t.erasure_id
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
  AND t.trace_id = ANY (@trace_ids::text[]);

-- name: EventsAfter :many
-- The next ledger rows of an environment after a seq, up to the cut, received at or after the retention floor.
SELECT environment_id, seq, kind, received_at, event_time, trace_id, span_id, payload, hash, prev_hash, content_hash, redacted_at
FROM evidence_event
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND seq > @after AND seq <= @cut AND received_at >= @received_from
ORDER BY seq
LIMIT @row_limit;

-- name: TextAfter :many
-- The next span_text rows of an environment after a row id, up to the ledger cut, received at or after the retention floor.
SELECT id, environment_id, seq, trace_id, span_id, location, "position", key, value, bytes, truncated, received_at, expired_at
FROM span_text
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND id > @after AND seq <= @cut AND received_at >= @received_from
ORDER BY id
LIMIT @row_limit;
