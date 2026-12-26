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
-- The next stored values of an environment after a row id, up to the ledger cut, received at or after the retention
-- floor: one row per value, which is its own row or, for a split value (value NULL), its first part, so that no page
-- cuts a value. expiring marks a value past the text retention of its project (the sweep's rule, by the database clock):
-- the caller shows it as expired at read_at, before the sweep has run. A project with no retention (NULL) never expires:
-- the coalesce keeps the row and the scan from breaking.
-- The first rows are picked with "part IS NULL OR part = 0": with coalesce(part, 0) the planner estimates far too few
-- rows, and reads and sorts the whole environment instead of walking span_text_export_idx.
WITH retention AS (
  SELECT p.text_retention_days FROM project p WHERE p.tenant_id = @tenant_id AND p.id = @project_id
)
SELECT t.id, t.environment_id, t.seq, t.trace_id, t.span_id, t.location, t."position", t.key, t.value, t.bytes,
       t.truncated, t.received_at, t.expired_at, t.part,
       coalesce((t.value IS NOT NULL OR (t.content_hash IS NOT NULL AND t.expired_at IS NULL))
                AND t.received_at < now() - make_interval(days => (SELECT text_retention_days FROM retention)), false)::bool AS expiring,
       now()::timestamptz AS read_at
FROM span_text t
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
  AND t.id > @after AND t.seq <= @cut AND t.received_at >= @received_from AND (t.part IS NULL OR t.part = 0)
ORDER BY t.id
LIMIT @row_limit;

-- name: TextParts :many
-- The parts of the split values of some spans, without their content: what tells which rows each value is made of and
-- its size. closes marks the part that closes its value, and gone one whose content is not there.
SELECT p.id, p.seq, p.location, p."position", p.key, p.part, p.bytes, p.expired_at, (p.part_tail IS NOT NULL)::bool AS closes,
       (c.hash IS NULL)::bool AS gone
FROM span_text p
LEFT JOIN span_text_content c ON c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
  AND c.hash = p.content_hash
WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
  AND p.trace_id = ANY (@trace_ids::text[]) AND p.span_id = ANY (@span_ids::text[]) AND p.seq = ANY (@seqs::bigint[])
  AND p.part IS NOT NULL AND p.received_at >= @received_from
ORDER BY p.id;

-- name: TextPieces :many
-- The bytes of the value each of these parts covers: those before its content, the content and, on the last one, those
-- after it.
SELECT p.id, (coalesce(p.part_lead, '') || coalesce(c.value, '') || coalesce(p.part_tail, ''))::text AS piece
FROM span_text p
LEFT JOIN span_text_content c ON c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
  AND c.hash = p.content_hash
WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
  AND p.id = ANY (@ids::bigint[]);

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
-- The next scores of an environment after a position (ref, time, id), the replaced versions too, created up to the cut.
-- ref is the trace id, or with @conversations the conversation: those of traces are read first, from the retention floor,
-- and those of conversations, which stay while they have a turn, follow. The branch not asked for is not scanned, and
-- each one reads one page from its own index. expiring marks a text past the text retention of its project, which the
-- sweep has not removed yet: the caller shows it as expired at read_at.
WITH retention AS (
  SELECT p.text_retention_days FROM project p WHERE p.tenant_id = @tenant_id AND p.id = @project_id
), page AS (
  (SELECT t.id FROM score t
   WHERE NOT @conversations::boolean
     AND t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
     AND t.trace_id >= @after_ref::text
     AND (t.trace_id > @after_ref::text OR t.created_at > @after_at
          OR (t.created_at = @after_at AND t.id > (@after_id::text)::uuid))
     AND t.created_at >= @received_from AND t.created_at <= @cut
   ORDER BY t.trace_id, t.created_at, t.id
   LIMIT @row_limit)
  UNION ALL
  (SELECT c.id FROM score c
   WHERE @conversations::boolean
     AND c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
     AND c.conversation_ref >= @after_ref::text
     AND (c.conversation_ref > @after_ref::text OR c.created_at > @after_at
          OR (c.created_at = @after_at AND c.id > (@after_id::text)::uuid))
     AND c.created_at <= @cut
   ORDER BY c.conversation_ref, c.created_at, c.id
   LIMIT @row_limit)
)
SELECT s.id::text AS id, s.environment_id, s.config_id, s.trace_id, s.conversation_ref, s.span_id, s.item_ref,
       s.value_num, s.value_text, s.comment, s.source, s.author_key, s.evaluator_run_id, s.created_at, s.superseded_at,
       s.text_expired_at,
       coalesce((s.value_text IS NOT NULL OR s.comment IS NOT NULL)
                AND s.created_at < now() - make_interval(days => (SELECT text_retention_days FROM retention)), false)::bool AS expiring,
       now()::timestamptz AS read_at
FROM page JOIN score s ON s.id = page.id
ORDER BY s.trace_id, s.conversation_ref, s.created_at, s.id;
