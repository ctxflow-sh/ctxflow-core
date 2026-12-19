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
