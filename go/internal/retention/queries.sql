-- name: ListTenantIDs :many
-- Every organization, by id. The table has no row-level security, so this runs in an unscoped transaction.
SELECT id FROM organization ORDER BY id;

-- name: ListTextRetentions :many
-- The projects of the tenant (the row policy hides a deleted one) and the days their text is kept.
SELECT id, text_retention_days FROM project WHERE tenant_id = @tenant_id ORDER BY id;

-- name: HasDueText :one
-- Whether the project has live text past its retention (one probe of the partial index span_text_live_idx).
-- The transaction has app.project_id set.
SELECT EXISTS (
    SELECT 1 FROM span_text
    WHERE tenant_id = @tenant_id AND project_id = @project_id AND value IS NOT NULL
      AND received_at < now() - make_interval(days => @days::int)
) AS due;

-- name: ExpireText :one
-- Expires one batch of the project's text past its retention: the row stays with its key and size, the value goes.
-- Returns how many rows.
WITH picked AS (
    SELECT p.id FROM span_text p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.value IS NOT NULL
      AND p.received_at < now() - make_interval(days => @days::int)
    LIMIT @batch::int
), expired AS (
    UPDATE span_text t SET value = NULL, expired_at = now()
    WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.id IN (SELECT k.id FROM picked k)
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
                  AND v.seq <= cut.seq) AS due
FROM cut;

-- name: DeleteSpanTextBatch :one
-- Deletes one batch of the span_text rows of the ledger events at or below the cut. Returns how many.
WITH deleted AS (
    DELETE FROM span_text d WHERE d.id IN (
        SELECT t.id FROM span_text t
        WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id AND t.seq <= @up_to::bigint
        LIMIT @batch::int)
    RETURNING 1
)
SELECT count(*)::bigint AS deleted FROM deleted;

-- name: DeleteSpanBatch :one
-- Deletes one batch of the span rows of the ledger events at or below the cut (the child tables go with their span).
WITH deleted AS (
    DELETE FROM span d WHERE d.id IN (
        SELECT t.id FROM span t
        WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id AND t.seq <= @up_to::bigint
        LIMIT @batch::int)
    RETURNING 1
)
SELECT count(*)::bigint AS deleted FROM deleted;

-- name: TrimLedger :one
-- ctxflow_ledger_trim: deletes up to batch ledger events at or below the cut and stores the floor; returns how many.
SELECT ctxflow_ledger_trim(@tenant_id::text, @project_id::text, @environment_id::text, @up_to::bigint, @batch::integer)::integer AS trimmed;

-- name: TrimEndUserTraces :exec
-- ctxflow_end_user_trace_trim: deletes the end-user lookup rows of the traces with no event left above the floor.
SELECT ctxflow_end_user_trace_trim(@tenant_id::text, @project_id::text, @environment_id::text);
