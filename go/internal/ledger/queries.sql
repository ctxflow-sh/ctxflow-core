-- name: EnsureChainHead :exec
-- Creates the chain head when missing.
INSERT INTO evidence_chain_head (tenant_id, project_id, environment_id, seq, hash)
VALUES (@tenant_id, @project_id, @environment_id, 0, NULL)
ON CONFLICT DO NOTHING;

-- name: LockChainHead :one
-- The chain head, locked until the transaction ends: appends of a chain are serialized by this row.
SELECT seq, hash
FROM evidence_chain_head
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
FOR UPDATE;

-- name: UpdateChainHead :exec
UPDATE evidence_chain_head
SET seq = @seq, hash = @hash
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id;

-- name: LatestStoredContent :many
-- The newest stored copy of each given content hash of one kind: one backward probe of evidence_event_content_idx
-- per hash, so the cost does not grow with the number of UTC days a content was stored on.
SELECT c.hash::text AS hash, c.received_at
FROM unnest(@hashes::text[]) AS h(hash)
CROSS JOIN LATERAL (
  SELECT e.content_hash AS hash, e.received_at
  FROM evidence_event e
  WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
    AND e.kind = @kind::text AND e.kind <> 'span' AND e.content_hash = h.hash
  ORDER BY e.seq DESC
  LIMIT 1
) c;

-- name: InsertEvidenceEvents :exec
-- Inserts the rows of an append, in seq order. rows is a JSON array of {seq, kind, event_ms, trace_id, span_id,
-- content_hash, payload, hash, prev_hash}: an event_ms of 0 stands for no event time, and the ids and the previous
-- hash are absent for NULL.
INSERT INTO evidence_event (tenant_id, project_id, environment_id, seq, kind, received_at, event_time, trace_id,
                            span_id, content_hash, payload, hash, prev_hash)
SELECT @tenant_id, @project_id, @environment_id, (e.value->>'seq')::bigint, e.value->>'kind', @received_at,
       CASE WHEN (e.value->>'event_ms')::bigint > 0
            THEN timestamptz 'epoch' + (e.value->>'event_ms')::bigint * interval '1 millisecond' END,
       e.value->>'trace_id', e.value->>'span_id', e.value->>'content_hash', e.value->'payload', e.value->>'hash',
       e.value->>'prev_hash'
FROM jsonb_array_elements(@rows::jsonb) AS e
ORDER BY (e.value->>'seq')::bigint;

-- name: AddMonthSpans :exec
-- Adds spans to the month counter of a chain. Called under the head lock, which already serializes its writers.
INSERT INTO usage_counter (tenant_id, project_id, environment_id, month, spans)
VALUES (@tenant_id, @project_id, @environment_id, to_date(@month::text, 'YYYY-MM-DD'), @spans)
ON CONFLICT (tenant_id, project_id, environment_id, month)
DO UPDATE SET spans = usage_counter.spans + excluded.spans;

-- name: InsertEndUserTraces :exec
-- The trace lookup of the end users named in the spans; a row that exists is left as it is. rows is a JSON array of
-- {user_ref, trace_id, first_seq}.
INSERT INTO end_user_trace (tenant_id, project_id, environment_id, user_ref, trace_id, first_seq)
SELECT @tenant_id, @project_id, @environment_id, e.value->>'user_ref', e.value->>'trace_id', (e.value->>'first_seq')::bigint
FROM jsonb_array_elements(@rows::jsonb) AS e
ON CONFLICT DO NOTHING;

-- name: ChainFloor :one
-- The retention floor a cut stored for the chain.
SELECT seq, hash, received_at
FROM evidence_chain_floor
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id;

-- name: ChainPage :many
-- The next page of ledger rows after a seq, by seq.
SELECT seq, kind, received_at, event_time, trace_id, span_id, content_hash, payload, hash, prev_hash, redacted_at
FROM evidence_event
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND seq > @after_seq::bigint
ORDER BY seq
LIMIT @page_size::int;

-- name: ChainHead :one
-- The stored head of the chain.
SELECT seq, hash
FROM evidence_chain_head
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id;

-- name: LedgerEventsOlder :many
-- A page of readable ledger rows of a chain, newest first, from the seq range [seq_from, seq_to) (seq_to NULL: up to
-- the head). Readable: received in the window, not of a trace with a pending end-user erasure. The seq range is
-- what narrows the read: the caller derives it from the retention start, the window and the cursor.
-- LedgerEventsNewer is the same query in the other order: sqlc cannot parameterise ORDER BY, and a CASE in it would
-- stop the planner from reading the seq index in either direction, so the two directions are two queries.
SELECT e.seq, e.kind, e.hash, e.prev_hash, e.content_hash, e.received_at, e.event_time, e.trace_id, e.span_id, e.redacted_at
FROM evidence_event e
WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
  AND e.seq >= @seq_from::bigint AND (sqlc.narg(seq_to)::bigint IS NULL OR e.seq < sqlc.narg(seq_to)::bigint)
  AND e.received_at >= @received_from AND e.received_at < @received_to
  AND NOT EXISTS (
    SELECT 1 FROM end_user_erasure_trace t
    WHERE t.tenant_id = e.tenant_id AND t.project_id = e.project_id AND t.environment_id = e.environment_id
      AND t.trace_id = e.trace_id)
ORDER BY e.seq DESC
LIMIT @row_limit::int;

-- name: LedgerEventsNewer :many
-- The same rows as LedgerEventsOlder, oldest first: the page that follows a seq toward the head.
SELECT e.seq, e.kind, e.hash, e.prev_hash, e.content_hash, e.received_at, e.event_time, e.trace_id, e.span_id, e.redacted_at
FROM evidence_event e
WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
  AND e.seq >= @seq_from::bigint AND (sqlc.narg(seq_to)::bigint IS NULL OR e.seq < sqlc.narg(seq_to)::bigint)
  AND e.received_at >= @received_from AND e.received_at < @received_to
  AND NOT EXISTS (
    SELECT 1 FROM end_user_erasure_trace t
    WHERE t.tenant_id = e.tenant_id AND t.project_id = e.project_id AND t.environment_id = e.environment_id
      AND t.trace_id = e.trace_id)
ORDER BY e.seq
LIMIT @row_limit::int;

-- name: LedgerFirstReceivedFrom :one
-- The seq of the first readable row received at or after a time, in the seq range [seq_from, seq_to): one forward
-- probe of evidence_event_received_idx.
SELECT e.seq
FROM evidence_event e
WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
  AND e.received_at >= @received_from
  AND e.seq >= @seq_from::bigint AND (sqlc.narg(seq_to)::bigint IS NULL OR e.seq < sqlc.narg(seq_to)::bigint)
  AND NOT EXISTS (
    SELECT 1 FROM end_user_erasure_trace t
    WHERE t.tenant_id = e.tenant_id AND t.project_id = e.project_id AND t.environment_id = e.environment_id
      AND t.trace_id = e.trace_id)
ORDER BY e.received_at, e.seq
LIMIT 1;

-- name: LedgerEventBySeq :one
-- One readable ledger row by seq, with the hash of the next row and the refs of its span row. Readable: after the stored floor, received at or
-- after the retention start, not of a trace with a pending end-user erasure.
SELECT e.seq, e.kind, e.hash, e.prev_hash, e.content_hash, e.received_at, e.event_time, e.trace_id, e.span_id,
       e.redacted_at, e.payload,
       n.hash AS next_hash, s.trace_ref AS span_trace_ref, s.span_ref
FROM evidence_event e
LEFT JOIN evidence_event n ON n.tenant_id = e.tenant_id AND n.project_id = e.project_id
                          AND n.environment_id = e.environment_id AND n.seq = e.seq + 1
LEFT JOIN span s ON s.tenant_id = e.tenant_id AND s.project_id = e.project_id AND s.environment_id = e.environment_id
                AND s.seq = e.seq AND e.kind = 'span'
WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
  AND e.seq = @seq::bigint
  AND e.seq > @floor_seq::bigint AND e.received_at >= @received_from
  AND NOT EXISTS (
    SELECT 1 FROM end_user_erasure_trace t
    WHERE t.tenant_id = e.tenant_id AND t.project_id = e.project_id AND t.environment_id = e.environment_id
      AND t.trace_id = e.trace_id)
ORDER BY e.seq
LIMIT 1;

-- name: LedgerEventByHash :one
-- One readable ledger row by chain hash (evidence_event_hash_idx), with the hash of the next row and the refs of its span row. Readable: after the stored floor, received at or
-- after the retention start, not of a trace with a pending end-user erasure.
SELECT e.seq, e.kind, e.hash, e.prev_hash, e.content_hash, e.received_at, e.event_time, e.trace_id, e.span_id,
       e.redacted_at, e.payload,
       n.hash AS next_hash, s.trace_ref AS span_trace_ref, s.span_ref
FROM evidence_event e
LEFT JOIN evidence_event n ON n.tenant_id = e.tenant_id AND n.project_id = e.project_id
                          AND n.environment_id = e.environment_id AND n.seq = e.seq + 1
LEFT JOIN span s ON s.tenant_id = e.tenant_id AND s.project_id = e.project_id AND s.environment_id = e.environment_id
                AND s.seq = e.seq AND e.kind = 'span'
WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
  AND e.hash = @hash::text
  AND e.seq > @floor_seq::bigint AND e.received_at >= @received_from
  AND NOT EXISTS (
    SELECT 1 FROM end_user_erasure_trace t
    WHERE t.tenant_id = e.tenant_id AND t.project_id = e.project_id AND t.environment_id = e.environment_id
      AND t.trace_id = e.trace_id)
ORDER BY e.seq
LIMIT 1;

-- name: LedgerTimeline :many
-- The events received in [received_from, received_to) per bucket: bounds are the start of each bucket, ascending
-- (bucket k, from 1, holds the rows received from bounds[k] up to bounds[k+1]); bounds is a JSON array of ISO times.
-- Reads received_at only.
SELECT width_bucket(e.received_at, (SELECT array_agg(b.v::timestamptz ORDER BY b.i) FROM jsonb_array_elements_text(@bounds::jsonb) WITH ORDINALITY AS b(v, i)))::int AS bucket, count(*)::bigint AS events
FROM evidence_event e
WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
  AND e.received_at >= @received_from AND e.received_at < @received_to
  AND e.seq > @floor_seq::bigint
GROUP BY 1;
