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
-- expiring marks a value past the text retention of its project (the sweep's rule, by the database clock): the
-- caller shows it as expired at read_at, before the sweep has run. A project with no retention (NULL) never expires:
-- the coalesce keeps the row and the scan from breaking.
WITH retention AS (
  SELECT p.text_retention_days FROM project p WHERE p.tenant_id = @tenant_id AND p.id = @project_id
)
SELECT t.id, t.environment_id, t.seq, t.trace_id, t.span_id, t.location, t."position", t.key, t.value, t.bytes,
       t.truncated, t.received_at, t.expired_at,
       coalesce(t.value IS NOT NULL AND t.received_at < now() - make_interval(days => (SELECT text_retention_days FROM retention)), false)::bool AS expiring,
       now()::timestamptz AS read_at
FROM span_text t
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
  AND t.id > @after AND t.seq <= @cut AND t.received_at >= @received_from
ORDER BY t.id
LIMIT @row_limit;

-- name: DatabaseNow :one
-- The clock of the database: the cut of the scores of the export.
SELECT now()::timestamptz AS now;

-- name: ListScoreFields :many
-- The score fields of a project, the archived ones too, in their order.
SELECT id, name, value_type, applies_to, description, position, annotatable, created_by, created_at, archived_at
FROM score_config
WHERE tenant_id = @tenant_id AND project_id = @project_id
ORDER BY position, created_at, id;

-- name: ScoresAfter :many
-- The next scores of traces of an environment after a position (trace, time, id), the replaced versions too, created up to the cut
-- and at or after the retention floor. expiring marks a text past the text retention of its project, which the sweep has
-- not removed yet: the caller shows it as expired at read_at.
WITH retention AS (
  SELECT p.text_retention_days FROM project p WHERE p.tenant_id = @tenant_id AND p.id = @project_id
)
SELECT s.id::text AS id, s.environment_id, s.config_id, s.trace_id, s.conversation_ref, s.span_id, s.item_ref, s.value_num, s.value_text, s.comment,
       s.source, s.author_key, s.evaluator_run_id, s.created_at, s.superseded_at, s.text_expired_at,
       coalesce((s.value_text IS NOT NULL OR s.comment IS NOT NULL)
                AND s.created_at < now() - make_interval(days => (SELECT text_retention_days FROM retention)), false)::bool AS expiring,
       now()::timestamptz AS read_at
FROM score s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.trace_id >= @after_trace::text
  AND (s.trace_id > @after_trace::text OR s.created_at > @after_at
       OR (s.created_at = @after_at AND s.id > (@after_id::text)::uuid))
  AND s.created_at >= @received_from AND s.created_at <= @cut
ORDER BY s.trace_id, s.created_at, s.id
LIMIT @row_limit;

-- name: ConversationScoresAfter :many
-- The next scores of conversations of an environment after a position (time, id), as ScoresAfter; they follow those of
-- the traces (score_trace_idx, on a null trace). The ones of a conversation with no span are left out: none is left from
-- the retention floor, or a pending erasure deleted them.
WITH retention AS (
  SELECT p.text_retention_days FROM project p WHERE p.tenant_id = @tenant_id AND p.id = @project_id
)
SELECT s.id::text AS id, s.environment_id, s.config_id, s.trace_id, s.conversation_ref, s.span_id, s.item_ref, s.value_num,
       s.value_text, s.comment, s.source, s.author_key, s.evaluator_run_id, s.created_at, s.superseded_at, s.text_expired_at,
       coalesce((s.value_text IS NOT NULL OR s.comment IS NOT NULL)
                AND s.created_at < now() - make_interval(days => (SELECT text_retention_days FROM retention)), false)::bool AS expiring,
       now()::timestamptz AS read_at
FROM score s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.trace_id IS NULL
  AND (s.created_at > @after_at OR (s.created_at = @after_at AND s.id > (@after_id::text)::uuid))
  AND s.created_at <= @cut
  AND EXISTS (
      SELECT 1 FROM span sp
      WHERE sp.tenant_id = @tenant_id AND sp.project_id = @project_id AND sp.environment_id = @environment_id
        AND sp.conversation_ref = s.conversation_ref AND sp.received_at >= @received_from
        AND NOT EXISTS (
            SELECT 1 FROM end_user_erasure_trace h
            WHERE h.tenant_id = @tenant_id AND h.project_id = @project_id AND h.environment_id = @environment_id
              AND h.trace_id = sp.trace_id))
ORDER BY s.created_at, s.id
LIMIT @row_limit;
