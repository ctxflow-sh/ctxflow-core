-- name: ListTenantIDs :many
-- Every organization, by id. The table has no row-level security, so this runs in an unscoped transaction.
SELECT id FROM organization ORDER BY id;

-- name: ListTextRetentions :many
-- The projects of the tenant (the row policy hides a deleted one) and the days their text is kept.
SELECT id, text_retention_days FROM project WHERE tenant_id = @tenant_id ORDER BY id;

-- name: HasDueText :one
-- Whether the project has something past its text retention: span text (inline values, one probe of the partial index
-- span_text_live_idx, or parts of split values), a content of a split value past it, or the text or comment of a score.
-- The transaction has app.project_id set.
SELECT (EXISTS (
    SELECT 1 FROM span_text t
    WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.value IS NOT NULL
      AND t.received_at < now() - make_interval(days => @days::int)
) OR coalesce((
    -- The oldest live part, read from the start of span_text_live_part_idx: with a filter on the age instead, the planner
    -- expects many matches among the expired rows and scans the table, also when nothing is due.
    SELECT t.received_at FROM span_text t
    WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.content_hash IS NOT NULL AND t.expired_at IS NULL
    ORDER BY t.received_at
    LIMIT 1
) < now() - make_interval(days => @days::int), false) OR EXISTS (
    -- A content this old has no live row once the rows due are expired (its last_seen_at is at most a day behind its
    -- newest row), so it is due by itself.
    SELECT 1 FROM span_text_content c
    WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id
      AND c.last_seen_at < now() - make_interval(days => @days::int) - interval '1 day'
) OR EXISTS (
    SELECT 1 FROM score s
    WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND (s.comment IS NOT NULL OR s.value_text IS NOT NULL)
      AND s.created_at < now() - make_interval(days => @days::int)
))::boolean AS due;

-- name: ExpireText :one
-- Expires one batch of the project's text past its retention: the row stays with its key and size, the value goes (a
-- part of a split value has none of its own: it only gets expired_at). Returns how many rows.
WITH inline_rows AS (
    SELECT p.id FROM span_text p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.value IS NOT NULL
      AND p.received_at < now() - make_interval(days => @days::int)
    LIMIT @batch::int
), part_rows AS (
    SELECT p.id FROM span_text p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.content_hash IS NOT NULL AND p.expired_at IS NULL
      AND p.received_at < now() - make_interval(days => @days::int)
    ORDER BY p.received_at
    LIMIT @batch::int
), picked AS (
    SELECT i.id FROM inline_rows i
    UNION ALL
    SELECT r.id FROM part_rows r
    LIMIT @batch::int
), expired AS (
    UPDATE span_text t SET value = NULL, expired_at = now()
    WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.id IN (SELECT k.id FROM picked k)
    RETURNING 1
)
SELECT count(*)::bigint AS expired FROM expired;

-- name: DeleteExpiredContents :one
-- Deletes one batch of the project's contents that were last seen a day or more before the retention cutoff and that
-- no live row uses. A content that an append touches meanwhile stays: the delete reads last_seen_at again. Returns how
-- many.
WITH old AS (
    SELECT c.environment_id, c.hash FROM span_text_content c
    WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id
      AND c.last_seen_at < now() - make_interval(days => @days::int) - interval '1 day'
      AND NOT EXISTS (SELECT 1 FROM span_text t
                       WHERE t.tenant_id = c.tenant_id AND t.project_id = c.project_id
                         AND t.environment_id = c.environment_id AND t.content_hash = c.hash AND t.expired_at IS NULL)
    LIMIT @batch::int
), sorted AS (
    SELECT o.environment_id, o.hash FROM old o ORDER BY o.environment_id, o.hash
), picked AS (
    -- Locked in hash order, as every delete and touch of contents. LATERAL, so that each one is read by its key.
    SELECT l.environment_id, l.hash FROM sorted s
    CROSS JOIN LATERAL (
        SELECT c.environment_id, c.hash FROM span_text_content c
        WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id
          AND c.environment_id = s.environment_id AND c.hash = s.hash
        FOR UPDATE
    ) l
), deleted AS (
    DELETE FROM span_text_content d USING picked k
    WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id
      AND d.environment_id = k.environment_id AND d.hash = k.hash
      AND d.last_seen_at < now() - make_interval(days => @days::int) - interval '1 day'
    RETURNING 1
)
SELECT count(*)::bigint AS deleted FROM deleted;

-- name: ExpireScoreText :one
-- Expires one batch of the score texts past the retention of the project, replaced versions included: the score stays
-- with its value, the text value and the comment go. Returns how many scores.
WITH picked AS (
    SELECT p.id FROM score p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND (p.comment IS NOT NULL OR p.value_text IS NOT NULL)
      AND p.created_at < now() - make_interval(days => @days::int)
    LIMIT @batch::int
), expired AS (
    UPDATE score s SET value_text = NULL, comment = NULL, text_expired_at = now()
    WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.id IN (SELECT k.id FROM picked k)
    RETURNING 1
)
SELECT count(*)::bigint AS expired FROM expired;

-- name: ListLedgerRetentions :many
-- The live environments of the tenant that have a ledger retention. A deleted environment belongs to the purge.
SELECT id, project_id, ledger_retention_days FROM environment
WHERE tenant_id = @tenant_id AND deleted_at IS NULL AND ledger_retention_days IS NOT NULL
ORDER BY id;

-- name: LedgerCut :one
-- The cut of an environment's ledger: the last seq before the first event received at or after the UTC day boundary
-- of (now - days), taking the smallest seq among the events within one second after it (the clocks of two processes
-- may differ by less than that); due says whether any event is at or below it. The transaction has app.project_id set.
WITH cutoff AS (
    SELECT date_trunc('day', now() AT TIME ZONE 'UTC' - make_interval(days => @days::int)) AT TIME ZONE 'UTC' AS at
), first_new AS (
    SELECT v.received_at FROM evidence_event v, cutoff
    WHERE v.tenant_id = @tenant_id AND v.project_id = @project_id AND v.environment_id = @environment_id
      AND v.received_at >= cutoff.at
    ORDER BY v.received_at, v.seq LIMIT 1
), cut AS (
    SELECT coalesce(
        (SELECT min(v.seq) - 1 FROM evidence_event v, cutoff, first_new
          WHERE v.tenant_id = @tenant_id AND v.project_id = @project_id AND v.environment_id = @environment_id
            AND v.received_at >= cutoff.at AND v.received_at <= first_new.received_at + interval '1 second'),
        (SELECT h.seq FROM evidence_chain_head h
          WHERE h.tenant_id = @tenant_id AND h.project_id = @project_id AND h.environment_id = @environment_id),
        0) AS seq
)
SELECT cut.seq::bigint AS cut_seq,
       EXISTS (SELECT 1 FROM evidence_event v
                WHERE v.tenant_id = @tenant_id AND v.project_id = @project_id AND v.environment_id = @environment_id
                  AND v.seq <= cut.seq) AS due,
       -- Old scores may be of traces that never arrived: ListOldScoreIDs pages through them.
       EXISTS (SELECT 1 FROM score s
                WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
                  AND s.created_at < date_trunc('day', now() AT TIME ZONE 'UTC' - make_interval(days => @days::int)) AT TIME ZONE 'UTC') AS old_scores
FROM cut;

-- name: DeleteSpanTextBatch :one
-- Deletes one batch of the span_text rows of the ledger events at or below the cut. Returns how many, and the content
-- hashes of the parts among them.
WITH deleted AS (
    DELETE FROM span_text d WHERE d.id IN (
        SELECT t.id FROM span_text t
        WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id AND t.seq <= @up_to::bigint
        LIMIT @batch::int)
    RETURNING d.content_hash
)
SELECT count(*)::bigint AS deleted,
       coalesce(array_agg(DISTINCT content_hash) FILTER (WHERE content_hash IS NOT NULL), '{}')::bytea[] AS hashes
FROM deleted;

-- name: LockContents :exec
-- Locks the contents of these hashes, in hash order, until the transaction ends. It runs before DeleteUnusedContents: of
-- two deletes of the rows of one content, the second waits here and then sees what the first committed.
SELECT c.hash FROM span_text_content c
WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
  AND c.hash = ANY(@hashes::bytea[])
ORDER BY c.hash
FOR UPDATE;

-- name: DeleteUnusedContents :exec
-- Of the contents of these hashes, deletes the ones that no row points to. It runs after the delete of the rows, in its
-- transaction.
DELETE FROM span_text_content c
WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
  AND c.hash = ANY(@hashes::bytea[])
  AND NOT EXISTS (SELECT 1 FROM span_text t
                   WHERE t.tenant_id = c.tenant_id AND t.project_id = c.project_id
                     AND t.environment_id = c.environment_id AND t.content_hash = c.hash);

-- name: DeleteSpanBatch :one
-- Deletes one batch of the span rows of the ledger events at or below the cut (the child tables go with their span).
-- conversations is the refs of the conversations those rows were of.
WITH deleted AS (
    DELETE FROM span d WHERE d.id IN (
        SELECT t.id FROM span t
        WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id AND t.seq <= @up_to::bigint
        LIMIT @batch::int)
    RETURNING d.conversation_ref
)
SELECT count(*)::bigint AS deleted,
       coalesce(array_agg(DISTINCT conversation_ref) FILTER (WHERE conversation_ref IS NOT NULL), '{}')::text[] AS conversations
FROM deleted;

-- name: DeleteEndedConversationScores :execrows
-- Of the conversations given, deletes the scores of the ones with no span left. While a trace of the environment is
-- pending erasure they stay: that conversation may have other turns that are only hidden, and the request decides.
DELETE FROM score s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.conversation_ref = ANY(@conversations::text[])
  AND NOT EXISTS (SELECT 1 FROM span p
                   WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id
                     AND p.environment_id = @environment_id AND p.conversation_ref = s.conversation_ref)
  AND NOT EXISTS (SELECT 1 FROM end_user_erasure_trace h
                   WHERE h.tenant_id = @tenant_id AND h.project_id = @project_id AND h.environment_id = @environment_id);

-- name: LockRetention :one
-- The retention of the environment, held until the transaction ends: it cannot be changed while scores are deleted by
-- it. NULL when the environment keeps everything.
SELECT ledger_retention_days FROM environment
WHERE tenant_id = @tenant_id AND project_id = @project_id AND id = @environment_id
FOR SHARE;

-- name: LockEnvironmentQueues :exec
-- Holds the annotation queues of the environment, in id order, before DeleteTrimmedScores deletes their items: a queue
-- being deleted is waited for before any of its items is locked. The deletion functions lock in the same order.
SELECT id FROM annotation_queue
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
ORDER BY id
FOR KEY SHARE;

-- name: ListTrimmedTraces :many
-- The traces that the next ledger batch leaves with no event: the traces of the batch that TrimLedger deletes (the same
-- rows, in the same order) that have no event above the cut. It runs before TrimLedger, in its transaction.
WITH batch AS (
    SELECT v.trace_id FROM evidence_event v
    WHERE v.tenant_id = @tenant_id AND v.project_id = @project_id AND v.environment_id = @environment_id
      AND v.seq <= @up_to::bigint
    ORDER BY v.seq
    LIMIT @batch::int
)
SELECT DISTINCT b.trace_id::text AS trace_id FROM batch b
WHERE b.trace_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM evidence_event a
                   WHERE a.tenant_id = @tenant_id AND a.project_id = @project_id
                     AND a.environment_id = @environment_id AND a.trace_id = b.trace_id AND a.seq > @up_to::bigint);

-- name: DeleteTrimmedQueueItems :exec
-- The annotation queue items of trimmed traces. They go before the scores of the traces, in a statement of their own:
-- the order in which a save on an item locks them.
DELETE FROM annotation_queue_item
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND trace_id = ANY(@trace_ids::text[]);

-- name: DeleteTrimmedScores :execrows
DELETE FROM score
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND trace_id = ANY(@trace_ids::text[]);

-- name: ListOldScoreIDs :many
-- One page of the scores older than the retention of the environment, in id order: what one step of the search for the
-- scores of traces that never arrived examines. The primary key bounds it, however many scores there are.
SELECT s.id::text AS id FROM score s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.created_at < date_trunc('day', now() AT TIME ZONE 'UTC' - make_interval(days => @days::int)) AT TIME ZONE 'UTC'
  AND s.id > (@after::text)::uuid
ORDER BY s.id
LIMIT @batch::int;

-- name: DeleteOrphanScores :execrows
-- Of the scores of one page, the ones whose trace has no ledger event (it never arrived) and the ones of a conversation
-- with no span, unless a trace of the environment is pending erasure.
DELETE FROM score d
WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id
  AND d.id = ANY((@ids::text[])::uuid[])
  AND CASE WHEN d.trace_id IS NOT NULL THEN
        NOT EXISTS (SELECT 1 FROM evidence_event e
                     WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id
                       AND e.environment_id = @environment_id AND e.trace_id = d.trace_id)
      ELSE
        NOT EXISTS (SELECT 1 FROM span p
                     WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id
                       AND p.environment_id = @environment_id AND p.conversation_ref = d.conversation_ref)
        AND NOT EXISTS (SELECT 1 FROM end_user_erasure_trace h
                         WHERE h.tenant_id = @tenant_id AND h.project_id = @project_id AND h.environment_id = @environment_id)
      END;

-- name: TrimLedger :one
-- ctxflow_ledger_trim: deletes up to batch ledger events at or below the cut and stores the floor; returns how many.
SELECT ctxflow_ledger_trim(@tenant_id::text, @project_id::text, @environment_id::text, @up_to::bigint, @batch::integer)::integer AS trimmed;

-- name: TrimEndUserTraces :exec
-- ctxflow_end_user_trace_trim: deletes the end-user lookup rows of the traces with no event left above the floor.
SELECT ctxflow_end_user_trace_trim(@tenant_id::text, @project_id::text, @environment_id::text);
