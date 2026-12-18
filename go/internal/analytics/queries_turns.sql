-- name: DetailSpans :many
-- The latest version of every span of the traces (a few, already narrowed by id; never a window), with the columns the
-- turn readers use: those of the per-trace labelling and what a turn page shows. Rows received before the retention
-- floor are hidden.
SELECT DISTINCT ON (s.trace_id, s.span_id)
  s.id, s.seq, s.received_at, s.trace_id, s.span_id, s.parent_span_id, s.name, s.service_name, s.started_at, s.ended_at,
  s.status, s.conversation_key, s.conversation_title, s.end_user_ref, s.pipeline_ref, s.pipeline_name, s.step_name,
  s.step_kind, s.step_attempt, s.step_status, s.turn_kind, s.agent_name, s.agent_key, s.llm_operation, s.llm_model,
  s.llm_tokens_in, s.llm_tokens_out, s.tool_name, s.tool_kind, s.tool_side, s.tool_remote, s.tool_status, s.tool_server,
  s.tool_declared_op, s.pair_id, s.app_protocol, s.app_side, s.app_operation, s.app_scheme, s.app_host, s.app_port, s.app_target,
  s.app_target_template, s.app_template_derived, s.app_system, s.app_server, s.app_status_code, s.app_status, s.app_declared_op,
  s.app_access, s.app_access_basis, s.app_protocol_call, s.obs_kind, s.obs_data_source
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.trace_id = ANY(@trace_ids::text[]) AND s.received_at >= @floor
ORDER BY s.trace_id, s.span_id, s.seq DESC;

-- name: CallItems :many
-- The first per_call retrieved items of each call (span row ids), by rank: the rest is cut here, not read.
SELECT x.span_id, x.rank, x.item_ref, x.score, x.kind, x.content_hash, x.text_hash, x.declared, x.verifiable, x.identified
FROM (
  SELECT d.span_id, d.rank, d.item_ref, d.score, d.kind, d.content_hash, d.text_hash, d.declared, d.verifiable, d.identified,
         row_number() OVER (PARTITION BY d.span_id ORDER BY d.rank) AS pos
  FROM span_document d
  WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id
    AND d.span_id = ANY(@span_ids::bigint[])
) x
WHERE x.pos <= @per_call::int
ORDER BY x.span_id, x.rank;

-- name: ConversationCandidates :many
-- The candidate conversations of the filters, newest first start first: the carriers of each key group by key (index
-- span_conversation_idx), the agent, user and document filters narrow to the traces that hold a match (candidates: the
-- turns refine them), and the dates are conditions on the aggregate. started bounds the first start; active asks that
-- the conversation overlaps the range. The keyset is the order.
SELECT c.conversation_key::text AS conversation_key, c.first_seen AS first_seen, c.last_seen AS last_seen
FROM (
  SELECT k.conversation_key, min(k.first_seen) AS first_seen, max(k.last_seen) AS last_seen
  FROM (
    SELECT s.conversation_key, min(s.started_at) AS first_seen,
           max(CASE WHEN @active::bool THEN coalesce(s.ended_at, s.started_at) ELSE s.started_at END) AS last_seen
    FROM span s
    WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
      AND s.conversation_key IS NOT NULL
      AND (NOT @has_floor::bool OR s.received_at >= @floor)
      AND (NOT @has_agent::bool OR s.trace_id IN (
        SELECT m.trace_id FROM span m
        WHERE m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id
          AND m.turn_kind = 'agent' AND coalesce(m.agent_name, m.agent_key) = @agent::text))
      AND (NOT @has_user::bool OR s.trace_id IN (
        SELECT m.trace_id FROM span m
        WHERE m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id
          AND m.end_user_ref = @end_user::text))
      AND (NOT @has_document::bool OR s.trace_id IN (
        SELECT c.trace_id FROM span c JOIN span_document d ON d.span_id = c.id
        WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
          AND d.kind = 'chunk' AND d.declared ->> 'ctxflow.source_id' = @document::text))
    GROUP BY s.conversation_key) k
  GROUP BY k.conversation_key
  HAVING CASE WHEN @active::bool THEN max(k.last_seen) >= @from_at::timestamptz ELSE min(k.first_seen) >= @from_at::timestamptz END
     AND min(k.first_seen) < @to_at::timestamptz
) c
WHERE (NOT @has_after::bool OR (c.first_seen, c.conversation_key) < (@after_first::timestamptz, @after_key::text))
ORDER BY c.first_seen DESC NULLS LAST, c.conversation_key DESC
LIMIT @max_rows::int;

-- name: ConversationTraces :many
-- The trace ids that carry each conversation key.
SELECT DISTINCT s.conversation_key::text AS conversation_key, s.trace_id
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.conversation_key = ANY(@keys::text[]) AND s.received_at >= @floor;

-- name: AgentRetrieves :one
-- Whether the agent has a retrieval call in any of its turns: the agent spans whose trace holds a retrieval call, minus
-- the sub-agents (walking up the parent chain, an agent or tool span comes before any step span).
WITH RECURSIVE cand AS (
  SELECT t.trace_id, t.span_id, t.parent_span_id FROM span t
  WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
    AND t.turn_kind = 'agent' AND coalesce(t.agent_name, t.agent_key) = @agent::text
    AND (SELECT 1 FROM span r WHERE r.tenant_id = t.tenant_id AND r.project_id = t.project_id
           AND r.environment_id = t.environment_id AND r.trace_id = t.trace_id AND r.tool_kind = 'retrieval' LIMIT 1) IS NOT NULL),
sub_up(trace_id, span_id, next, state, depth) AS (
  SELECT c.trace_id, c.span_id, c.parent_span_id, 0, 0 FROM cand c WHERE c.parent_span_id IS NOT NULL
  UNION ALL
  SELECT u.trace_id, u.span_id, p.parent_span_id,
         CASE WHEN p.turn_kind = 'agent' OR p.tool_kind IS NOT NULL THEN 1 WHEN p.step_name IS NOT NULL THEN 2 ELSE 0 END,
         u.depth + 1
  FROM sub_up u CROSS JOIN LATERAL (
    SELECT p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name FROM span p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
      AND p.trace_id = u.trace_id AND p.span_id = u.next
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
sub_roots AS (SELECT DISTINCT trace_id, span_id FROM sub_up WHERE state = 1)
SELECT EXISTS (
  SELECT 1 FROM cand c WHERE NOT EXISTS (SELECT 1 FROM sub_roots s WHERE s.trace_id = c.trace_id AND s.span_id = c.span_id)) AS retrieves;

-- name: AnyRetrievalCall :one
-- Whether the environment has at least one retrieval call (any time, any agent).
SELECT EXISTS (
  SELECT 1 FROM span s
  WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
    AND s.tool_kind = 'retrieval' LIMIT 1) AS has_retrieval;

-- name: ResolveConversationRef :one
-- The conversation key of a ref when the environment has a span with that ref: one probe of span_conversation_ref_idx.
SELECT s.conversation_key::text AS conversation_key
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.conversation_ref = @ref::text AND s.received_at >= @floor
LIMIT 1;

-- name: AgentInWindow :one
-- Whether the environment has a turn span of the agent (an agent span that is no sub-agent) received in the window: the
-- window narrows first, on the activity index.
WITH RECURSIVE cand AS (
  SELECT t.trace_id, t.span_id, t.parent_span_id FROM span t
  WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
    AND t.received_at >= @from_at AND t.received_at < @to_at
    AND t.turn_kind = 'agent' AND coalesce(t.agent_name, t.agent_key) = @agent::text),
sub_up(trace_id, span_id, next, state, depth) AS (
  SELECT c.trace_id, c.span_id, c.parent_span_id, 0, 0 FROM cand c WHERE c.parent_span_id IS NOT NULL
  UNION ALL
  SELECT u.trace_id, u.span_id, p.parent_span_id,
         CASE WHEN p.turn_kind = 'agent' OR p.tool_kind IS NOT NULL THEN 1 WHEN p.step_name IS NOT NULL THEN 2 ELSE 0 END,
         u.depth + 1
  FROM sub_up u CROSS JOIN LATERAL (
    SELECT p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name FROM span p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
      AND p.trace_id = u.trace_id AND p.span_id = u.next
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
sub_roots AS (SELECT DISTINCT trace_id, span_id FROM sub_up WHERE state = 1)
SELECT EXISTS (
  SELECT 1 FROM cand c WHERE NOT EXISTS (SELECT 1 FROM sub_roots s WHERE s.trace_id = c.trace_id AND s.span_id = c.span_id)) AS found;

-- name: RecordArtifacts :many
-- The records a record_write span declared as written: its output artifacts of kind record, in order.
SELECT r.span_id, r.artifact_ref, r.version_label
FROM span_artifact_ref r
WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
  AND r.span_id = ANY(@span_ids::bigint[]) AND r.direction = 'output' AND r.artifact_kind = 'record'
ORDER BY r.span_id, r.position;

-- name: ChunkOrdinals :many
-- Number of each chunk in its document: the 1-based position of its item_ref among the distinct retrieved item_refs of
-- the document in the environment, by first retrieval (span start) then item_ref. The chunks of a document are those
-- its ingestion spans name (span_artifact_ref document, span_chunk).
SELECT w.source_id::text AS source_id, w.item_ref::text AS item_ref, w.ordinal::int AS ordinal FROM (
  SELECT g.source_id, g.item_ref,
         (row_number() OVER (PARTITION BY g.source_id ORDER BY g.first_at NULLS LAST, g.item_ref))::int AS ordinal
  FROM (
    SELECT k.source_id, k.chunk_id AS item_ref, min(sp.started_at) AS first_at
    FROM (
      SELECT DISTINCT r.artifact_ref AS source_id, c.chunk_id
      FROM span_artifact_ref r JOIN span_chunk c ON c.span_id = r.span_id
      WHERE r.tenant_id = @tenant_id AND r.project_id = @project_id AND r.environment_id = @environment_id
        AND r.artifact_kind = 'document' AND r.artifact_ref = ANY(@source_ids::text[])) k
    JOIN span_document d ON d.item_ref = k.chunk_id AND d.tenant_id = @tenant_id AND d.project_id = @project_id
      AND d.environment_id = @environment_id AND d.identified AND d.kind = 'chunk'
    JOIN span sp ON sp.id = d.span_id AND sp.received_at >= @floor AND NOT EXISTS (
      SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id
        AND l.trace_id = sp.trace_id AND l.span_id = sp.span_id AND l.seq > sp.seq)
    GROUP BY 1, 2) g) w
WHERE w.item_ref = ANY(@item_refs::text[]);

-- name: PipelineRunName :one
-- The name a pipeline run declares (the smallest of its spans'); no row when it declares none.
SELECT s.pipeline_name::text AS name
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.pipeline_ref = @pipeline_ref::text AND s.pipeline_name IS NOT NULL AND s.received_at >= @floor
ORDER BY s.pipeline_name
LIMIT 1;

-- name: ProjectTextSettings :one
-- The text switch and the retention of the project.
SELECT p.store_text, p.text_retention_days::int AS retention_days
FROM project p
WHERE p.tenant_id = @tenant_id AND p.id = @project_id;

-- name: TextRowsBySpan :many
-- The own text rows (span and status locations) of some spans of one trace, by key, with their omitted markers. A row
-- is live when it holds a value received inside the text retention (live_from); a row past it, or already swept, is
-- expired.
SELECT t.id, t.seq, t.span_id, t.key, t.bytes, t.truncated, t.received_at, t.omitted_keys,
       (t.value IS NOT NULL AND t.received_at >= @live_from)::bool AS live,
       (t.expired_at IS NOT NULL OR (t.value IS NOT NULL AND t.received_at < @live_from))::bool AS expired
FROM span_text t
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
  AND t.trace_id = @trace_id::text AND t.span_id = ANY(@span_ids::text[]) AND t.received_at >= @floor
  AND t.location IN ('span', 'status') AND t.key = ANY(@keys::text[])
ORDER BY t.seq, t.id;

-- name: TextRowsByPair :many
-- The text rows of the items shown, by (span version seq, key); one more row than the cap tells the cap cut.
SELECT t.id, t.seq, t.span_id, t.key, t.bytes, t.truncated, t.received_at, t.omitted_keys,
       (t.value IS NOT NULL AND t.received_at >= @live_from)::bool AS live,
       (t.expired_at IS NOT NULL OR (t.value IS NOT NULL AND t.received_at < @live_from))::bool AS expired
FROM span_text t
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
  AND t.trace_id = @trace_id::text AND t.location = 'span' AND t.received_at >= @floor
  AND t.seq = ANY(@seqs::bigint[]) AND (t.seq::text || '|' || t.key) = ANY(@pairs::text[])
ORDER BY t.seq, t.id
LIMIT @row_limit;

-- name: TextOmittedMarkers :many
-- The omitted-texts marker of each span version that returned items.
SELECT t.id, t.seq, t.span_id, t.key, t.bytes, t.truncated, t.received_at, t.omitted_keys,
       (t.value IS NOT NULL AND t.received_at >= @live_from)::bool AS live,
       (t.expired_at IS NOT NULL OR (t.value IS NOT NULL AND t.received_at < @live_from))::bool AS expired
FROM span_text t
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
  AND t.trace_id = @trace_id::text AND t.seq = ANY(@seqs::bigint[]) AND t.key = @omitted_key::text AND t.received_at >= @floor
  AND t.location IN ('span', 'status');

-- name: TextFallbackRows :many
-- The text rows of one role of the turn's own spans, first start (or last) first; at most row_limit.
SELECT t.id, t.seq, t.span_id, t.key, t.bytes, t.truncated, t.received_at, t.omitted_keys,
       (t.value IS NOT NULL AND t.received_at >= @live_from)::bool AS live,
       (t.expired_at IS NOT NULL OR (t.value IS NOT NULL AND t.received_at < @live_from))::bool AS expired
FROM span_text t
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
  AND t.trace_id = @trace_id::text AND t.span_id = ANY(@span_ids::text[]) AND t.received_at >= @floor
  AND t.location = 'span' AND t.key = ANY(@keys::text[])
ORDER BY CASE WHEN @first::bool THEN t.started_at END ASC NULLS LAST,
         CASE WHEN NOT @first::bool THEN t.started_at END DESC NULLS LAST,
         CASE WHEN @first::bool THEN t.seq END ASC,
         CASE WHEN NOT @first::bool THEN t.seq END DESC
LIMIT @row_limit;

-- name: TextValues :many
-- The values of live text rows, by id.
SELECT t.id, t.value::text AS value
FROM span_text t
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
  AND t.id = ANY(@ids::bigint[]) AND t.value IS NOT NULL AND t.received_at >= @live_from AND t.received_at >= @floor;
