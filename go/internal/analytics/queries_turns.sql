-- name: DetailSpans :many
-- The latest version of every span of the traces (a few, already narrowed by id; never a window), with the columns the
-- turn readers use: those of the per-trace labelling and what a turn page shows. Rows received before the retention
-- floor are hidden.
SELECT DISTINCT ON (s.trace_id, s.span_id)
  s.id, s.seq, s.received_at, s.trace_id, s.span_id, s.parent_span_id, s.name, s.service_name, s.started_at, s.ended_at,
  s.status, s.conversation_key, s.conversation_title, s.end_user_ref, s.pipeline_ref, s.pipeline_name, s.step_name,
  s.step_kind, s.step_attempt, s.step_status, s.turn_kind, s.agent_name, s.agent_key, s.llm_operation, s.llm_model,
  s.llm_tokens_in, s.llm_tokens_out, s.llm_provider, s.llm_tokens_cache_read, s.llm_tokens_cache_write, s.tool_name, s.tool_kind, s.tool_side, s.tool_remote, s.tool_status, s.tool_server,
  s.tool_declared_op, s.pair_id, s.app_protocol, s.app_side, s.app_operation, s.app_scheme, s.app_host, s.app_port, s.app_target,
  s.app_target_template, s.app_template_derived, s.app_system, s.app_server, s.app_status_code, s.app_status, s.app_declared_op,
  s.app_access, s.app_access_basis, s.app_protocol_call, s.obs_kind, s.obs_data_source,
  s.selection_name, s.selection_reason, s.selection_received, s.prompt_name, s.prompt_version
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
    AND d.span_id = ANY(@span_ids::bigint[]) AND NOT d.dropped
) x
WHERE x.pos <= @per_call::int
ORDER BY x.span_id, x.rank;

-- name: ItemKeys :many
-- What the delivery rule reads of every item row of these spans (span row ids of the turns of a page), the left-out ones
-- included.
SELECT d.span_id, d.rank, d.item_ref, d.kind, d.text_hash, d.dropped
FROM span_document d
WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id
  AND d.span_id = ANY(@span_ids::bigint[])
ORDER BY d.span_id, d.rank;

-- name: ItemsAt :many
-- The item rows at these positions (a span row id and a rank each): the ones a page shows and CallItems does not read.
SELECT d.span_id, d.rank, d.item_ref, d.score, d.kind, d.content_hash, d.text_hash, d.declared, d.verifiable, d.identified
FROM span_document d
WHERE d.tenant_id = @tenant_id AND d.project_id = @project_id AND d.environment_id = @environment_id
  AND d.span_id = ANY(@span_ids::bigint[])
  AND (d.span_id, d.rank) IN (SELECT unnest(@span_ids::bigint[]), unnest(@ranks::int[]));

-- name: ConversationCandidates :many
-- The candidate conversations of the filters, newest first start first: the spans of each key group by key (index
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
      AND (sqlc.narg('keys')::text[] IS NULL OR s.conversation_key = ANY(sqlc.narg('keys')::text[]))
      AND (NOT @has_floor::bool OR s.received_at >= @floor)
      AND (NOT @has_agent::bool OR s.trace_id IN (
        SELECT m.trace_id FROM span m
        WHERE m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id
          AND m.received_at >= @floor AND m.turn_kind = 'agent' AND coalesce(m.agent_name, m.agent_key) = @agent::text))
      AND (NOT @has_user::bool OR s.trace_id IN (
        SELECT m.trace_id FROM span m
        WHERE m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id
          AND m.received_at >= @floor AND m.end_user_ref = @end_user::text))
      AND (NOT @has_document::bool OR s.trace_id IN (
        SELECT c.trace_id FROM span c JOIN span_document d ON d.span_id = c.id
        WHERE c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
          AND c.received_at >= @floor AND d.kind = 'chunk' AND NOT d.dropped AND d.declared ->> 'ctxflow.source_id' = @document::text))
    GROUP BY s.conversation_key) k
  GROUP BY k.conversation_key
  HAVING CASE WHEN @active::bool THEN max(k.last_seen) >= @from_at::timestamptz ELSE min(k.first_seen) >= @from_at::timestamptz END
     AND min(k.first_seen) < @to_at::timestamptz
) c
WHERE (NOT @has_after::bool OR (c.first_seen, c.conversation_key) < (@after_first::timestamptz, @after_key::text))
ORDER BY c.first_seen DESC NULLS LAST, c.conversation_key DESC
LIMIT @max_rows::int;

-- name: PromptTraces :many
-- The traces with a model call of the window that used the prompt (index span_activity_started_idx). Their conversations
-- are read apart, with the ids as a parameter: an array of a subquery is not hashed when it ends up as a filter.
SELECT DISTINCT m.trace_id
FROM span m
WHERE m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id
  AND m.received_at >= @floor AND m.llm_operation IS NOT NULL
  AND m.started_at >= @from_at::timestamptz AND m.started_at < @to_at::timestamptz
  AND m.prompt_name = @prompt_name::text
  AND (sqlc.narg('prompt_version')::integer IS NULL OR m.prompt_version = sqlc.narg('prompt_version')::integer);

-- name: TraceConversationKeys :many
-- The conversation keys of the spans of the traces given (span_identity_idx).
SELECT DISTINCT s.conversation_key::text AS conversation_key
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.trace_id = ANY(@trace_ids::text[]) AND s.conversation_key IS NOT NULL AND s.received_at >= @floor;

-- name: ConversationTraces :many
-- The trace ids that carry each conversation key.
SELECT DISTINCT s.conversation_key::text AS conversation_key, s.trace_id
FROM span s
WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
  AND s.conversation_key = ANY(@keys::text[]) AND s.received_at >= @floor;

-- name: AgentRetrievesRound :many
-- One round of the probe "does the agent have a retrieval call in any of its turns": the next batch of the agent spans
-- whose trace holds a retrieval call (keyset on received_at and the row id, the order of span_activity_received_idx), each marked as a turn when it is no sub-agent (walking up
-- the parent chain, an agent or tool span comes before any step span).
WITH RECURSIVE cand AS (
  SELECT t.id, t.received_at, t.trace_id, t.span_id, t.parent_span_id FROM span t
  WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id AND t.received_at >= @received_floor
    AND t.turn_kind = 'agent' AND coalesce(t.agent_name, t.agent_key) = @agent::text
    AND (t.received_at, t.id) > (@after_at::timestamptz, @after_id::bigint)
    AND (SELECT 1 FROM span r WHERE r.tenant_id = t.tenant_id AND r.project_id = t.project_id
           AND r.environment_id = t.environment_id AND r.trace_id = t.trace_id AND r.received_at >= @received_floor AND r.tool_kind = 'retrieval' LIMIT 1) IS NOT NULL
  ORDER BY t.received_at, t.id LIMIT @batch_size::int),
ancestor_walk(id, trace_id, next, state, depth) AS (
  SELECT c.id, c.trace_id, c.parent_span_id, 0, 0 FROM cand c WHERE c.parent_span_id IS NOT NULL
  UNION ALL
  SELECT u.id, u.trace_id, p.parent_span_id,
         CASE WHEN p.turn_kind = 'agent' OR p.tool_kind IS NOT NULL THEN 1 WHEN p.step_name IS NOT NULL THEN 2 ELSE 0 END,
         u.depth + 1
  FROM ancestor_walk u CROSS JOIN LATERAL (
    SELECT p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name FROM span p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id AND p.received_at >= @received_floor
      AND p.trace_id = u.trace_id AND p.span_id = u.next
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
sub_agent_spans AS (SELECT DISTINCT id FROM ancestor_walk WHERE state = 1)
SELECT c.id, c.received_at, NOT EXISTS (SELECT 1 FROM sub_agent_spans s WHERE s.id = c.id) AS is_turn
FROM cand c ORDER BY c.received_at, c.id;

-- name: AnyRetrievalCall :one
-- Whether the environment has at least one retrieval call (any time, any agent).
SELECT EXISTS (
  SELECT 1 FROM span s
  WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id AND s.received_at >= @received_floor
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
  WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id AND t.received_at >= @received_floor
    AND t.received_at >= @from_at AND t.received_at < @to_at
    AND t.turn_kind = 'agent' AND coalesce(t.agent_name, t.agent_key) = @agent::text),
ancestor_walk(trace_id, span_id, next, state, depth) AS (
  SELECT c.trace_id, c.span_id, c.parent_span_id, 0, 0 FROM cand c WHERE c.parent_span_id IS NOT NULL
  UNION ALL
  SELECT u.trace_id, u.span_id, p.parent_span_id,
         CASE WHEN p.turn_kind = 'agent' OR p.tool_kind IS NOT NULL THEN 1 WHEN p.step_name IS NOT NULL THEN 2 ELSE 0 END,
         u.depth + 1
  FROM ancestor_walk u CROSS JOIN LATERAL (
    SELECT p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name FROM span p
    WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id AND p.received_at >= @received_floor
      AND p.trace_id = u.trace_id AND p.span_id = u.next
    ORDER BY p.seq DESC NULLS LAST LIMIT 1) p
  WHERE u.state = 0 AND u.next IS NOT NULL AND u.depth < 32),
sub_agent_spans AS (SELECT DISTINCT trace_id, span_id FROM ancestor_walk WHERE state = 1)
SELECT EXISTS (
  SELECT 1 FROM cand c WHERE NOT EXISTS (SELECT 1 FROM sub_agent_spans s WHERE s.trace_id = c.trace_id AND s.span_id = c.span_id)) AS found;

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
      AND d.environment_id = @environment_id AND d.identified AND d.kind = 'chunk' AND NOT d.dropped
    JOIN span sp ON sp.id = d.span_id AND sp.received_at >= @floor AND NOT EXISTS (
      SELECT 1 FROM span l WHERE l.tenant_id = @tenant_id AND l.project_id = @project_id AND l.environment_id = @environment_id AND l.received_at >= @floor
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
-- The text switch and the retention of the project, and the instant the live text starts at: now minus the retention, by
-- the database clock (the clock the text sweep cuts at).
SELECT p.store_text, p.text_retention_days::int AS retention_days,
       (now() - make_interval(days => p.text_retention_days))::timestamptz AS live_from
FROM project p
WHERE p.tenant_id = @tenant_id AND p.id = @project_id;

-- name: TextRowsBySpan :many
-- Every read of text rows returns one row shape; turn and value are empty where a read has none. stored is the bytes of the
-- value as stored, what it takes of a read budget.
-- The own text rows of some spans of some traces: span and status rows by key or by indexed-message key pattern, and event
-- rows by key, with their omitted markers. A row is live when it holds a value received inside the text retention
-- (live_from); a row past it, or already swept, is expired.
SELECT ((t.location = 'span' AND (coalesce(f.value, t.value) = 'null' OR (left(coalesce(f.value, t.value), 64) ~ '^\s*[\[{]'
        AND (t.truncated OR t.content_hashes IS NOT NULL OR right(coalesce(f.value, t.value), 64) ~ '[\]}]\s*$')))) IS TRUE)::bool AS structured,
       false::bool AS more,
       ''::text AS turn, t.id, t.seq, t.trace_id, t.span_id, t.location, t.position, t.key, t.bytes, t.truncated, t.received_at, t.omitted_keys,
       ((t.value IS NOT NULL OR (t.content_hashes IS NOT NULL AND p.found = p.n)) AND t.received_at >= @live_from)::bool AS live,
       (t.expired_at IS NOT NULL OR p.found < p.n
        OR ((t.value IS NOT NULL OR t.content_hashes IS NOT NULL) AND t.received_at < @live_from))::bool AS expired,
       coalesce(cardinality(t.content_hashes), 0)::int AS contents, coalesce(left(f.value, 1) = '{', false)::bool AS object,
       (coalesce(octet_length(t.value), 0) + p.size)::int AS stored, ''::text AS value
FROM span_text t
LEFT JOIN LATERAL (
  SELECT count(*) AS n, count(c.hash) AS found, coalesce(sum(octet_length(c.value)), 0) AS size
  FROM unnest(t.content_hashes) AS h(hash)
  LEFT JOIN span_text_content c ON c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
    AND c.hash = h.hash
) AS p ON true
LEFT JOIN span_text_content f ON f.tenant_id = @tenant_id AND f.project_id = @project_id AND f.environment_id = @environment_id
  AND f.hash = t.content_hashes[1]
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
  AND t.trace_id = ANY(@trace_ids::text[]) AND t.span_id = ANY(@span_ids::text[]) AND t.received_at >= @floor
  AND ((t.location IN ('span', 'status') AND (lower(t.key) = ANY(@keys::text[]) OR lower(t.key) ~ ANY(@key_patterns::text[])))
       OR (t.location = 'event' AND lower(t.key) = ANY(@event_keys::text[])))
ORDER BY t.seq, t.id;

-- name: TextRowsByPair :many
-- The text rows of the items shown, by (span version seq, key); one more row than the cap tells the cap cut.
SELECT ''::text AS turn, t.id, t.seq, t.trace_id, t.span_id, t.location, t.position, t.key, t.bytes, t.truncated, t.received_at, t.omitted_keys,
       ((t.value IS NOT NULL OR (t.content_hashes IS NOT NULL AND p.found = p.n)) AND t.received_at >= @live_from)::bool AS live,
       (t.expired_at IS NOT NULL OR p.found < p.n
        OR ((t.value IS NOT NULL OR t.content_hashes IS NOT NULL) AND t.received_at < @live_from))::bool AS expired,
       coalesce(cardinality(t.content_hashes), 0)::int AS contents, coalesce(left(f.value, 1) = '{', false)::bool AS object,
       (coalesce(octet_length(t.value), 0) + p.size)::int AS stored, ''::text AS value
FROM span_text t
LEFT JOIN LATERAL (
  SELECT count(*) AS n, count(c.hash) AS found, coalesce(sum(octet_length(c.value)), 0) AS size
  FROM unnest(t.content_hashes) AS h(hash)
  LEFT JOIN span_text_content c ON c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
    AND c.hash = h.hash
) AS p ON true
LEFT JOIN span_text_content f ON f.tenant_id = @tenant_id AND f.project_id = @project_id AND f.environment_id = @environment_id
  AND f.hash = t.content_hashes[1]
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
  AND t.trace_id = ANY(@trace_ids::text[]) AND t.location = 'span' AND t.received_at >= @floor
  AND t.seq = ANY(@seqs::bigint[]) AND (t.seq::text || '|' || t.key) = ANY(@pairs::text[])
ORDER BY t.seq, t.id
LIMIT @row_limit;

-- name: TextOmittedMarkers :many
-- The omitted-texts marker of each span version that returned items. A marker has no value.
SELECT ''::text AS turn, t.id, t.seq, t.trace_id, t.span_id, t.location, t.position, t.key, t.bytes, t.truncated, t.received_at, t.omitted_keys,
       false::bool AS live, (t.expired_at IS NOT NULL)::bool AS expired, 0::int AS contents, false::bool AS object,
       0::int AS stored, ''::text AS value
FROM span_text t
WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
  AND t.trace_id = ANY(@trace_ids::text[]) AND t.seq = ANY(@seqs::bigint[]) AND t.key = @omitted_key::text AND t.received_at >= @floor
  AND t.location IN ('span', 'status');

-- name: TextSideRows :many
-- For each of some turns, the text rows of one role of one of the spans wanted (the turn span, or the turn's own LLM
-- spans): those of the latest copy of the span that starts first (or last) among the ones that have a text of the role,
-- or an omitted marker that stands for one. A role row is a whole-text key, an indexed message or an event text; an
-- indexed role or part type does not make a span have one, and an indexed tool call only when its key is in call_patterns. The indexed messages come by their index and the events
-- by their position: only the last `tail` of each are read, and of a list of messages kept on one row only its last `tail`
-- messages (contents from `lo` on; a wrapped list keeps the one after them). more is true when some were left out. wanted is [{"turn", "trace_id", "span_ids"}].
SELECT r.structured, r.more, w.turn::text AS turn, r.id, r.seq, r.trace_id, r.span_id, r.location, r.position, r.key, r.bytes, r.truncated,
       r.received_at, r.omitted_keys, r.live, r.expired, r.contents, r.object, r.stored, ''::text AS value
FROM jsonb_to_recordset(@wanted::jsonb) AS w(turn text, trace_id text, span_ids text[])
JOIN LATERAL (
  SELECT t.id, t.seq, t.trace_id, t.span_id, t.location, t.position, t.key, t.bytes, t.truncated, t.received_at, t.omitted_keys, k.more,
         ((t.value IS NOT NULL OR (t.content_hashes IS NOT NULL AND p.found = p.n)) AND t.received_at >= @live_from)::bool AS live,
         (t.expired_at IS NOT NULL OR p.found < p.n
          OR ((t.value IS NOT NULL OR t.content_hashes IS NOT NULL) AND t.received_at < @live_from))::bool AS expired,
         coalesce(cardinality(t.content_hashes), 0)::int AS contents, coalesce(left(f.value, 1) = '{', false)::bool AS object,
         (coalesce(octet_length(t.value), 0) + p.size)::int AS stored,
         ((t.location = 'span' AND (coalesce(f.value, t.value) = 'null' OR (left(coalesce(f.value, t.value), 64) ~ '^\s*[\[{]'
        AND (t.truncated OR t.content_hashes IS NOT NULL OR right(coalesce(f.value, t.value), 64) ~ '[\]}]\s*$')))) IS TRUE)::bool AS structured
  FROM (
    SELECT m.id, m.back, bool_or(m.back > @tail::bigint OR coalesce(m.elements, 0) > @tail::bigint) OVER () AS more
    FROM (
      SELECT g.id, g.wrapper AS wrapper, g.elements AS elements, dense_rank() OVER (
               PARTITION BY CASE WHEN g.message_index IS NOT NULL THEN regexp_replace(lower(g.key), '[.][0-9].*$', '')
                                 WHEN g.split AND lower(g.key) = ANY(@list_keys::text[]) THEN concat_ws(' ', g.seq, g.position, g.key)
                                 WHEN g.location = 'event' THEN 'event'
                                 ELSE concat_ws(' ', g.location, g.key) END
               ORDER BY CASE WHEN g.message_index IS NOT NULL THEN g.message_index
                             WHEN g.location = 'event' THEN g.position
                             ELSE 0 END DESC) AS back
      FROM (
        SELECT s.id, s.seq, s.location, s.position, s.key, s.content_hashes IS NOT NULL AS split,
               (lower(s.key) = ANY(@wrapped_keys::text[]) AND cardinality(s.content_hashes) > 2)::int AS wrapper,
               (CASE WHEN lower(s.key) = ANY(@list_keys::text[])
                     THEN cardinality(s.content_hashes) - 2 * (lower(s.key) = ANY(@wrapped_keys::text[]) AND cardinality(s.content_hashes) > 2)::int
                     END)::int AS elements,
               substring(lower(s.key) FROM '^(?:llm[.](?:input|output)_messages|gen_ai[.](?:prompt|completion))[.]([0-9]{1,9})[.]')::int AS message_index
        FROM span_text s
        WHERE s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id
          AND s.trace_id = w.trace_id AND s.received_at >= @floor
          AND (s.span_id, s.seq) IN (
            SELECT p.span_id, max(p.seq)
            FROM span_text p
            WHERE p.tenant_id = @tenant_id AND p.project_id = @project_id AND p.environment_id = @environment_id
              AND p.trace_id = w.trace_id AND p.span_id = ANY(w.span_ids) AND p.received_at >= @floor
              AND ((p.location = 'span' AND (lower(p.key) = ANY(@keys::text[]) OR (lower(p.key) ~ ANY(@key_patterns::text[])
                      AND lower(p.key) !~ '([.](role|type|arguments|function_call_arguments_json)|[.]tool_calls[.][0-9]+[.]name)$')
                  OR lower(p.key) ~ ANY(@call_patterns::text[])))
                   OR (p.location = 'event' AND lower(p.key) = ANY(@event_keys::text[]))
                   OR (p.location IN ('span', 'status') AND p.key = @omitted_key::text AND EXISTS (
                         SELECT 1 FROM unnest(p.omitted_keys) AS o(name)
                         WHERE lower(o.name) = ANY(@keys::text[]) OR lower(o.name) = ANY(@event_keys::text[])
                            OR lower(o.name) ~ ANY(@key_patterns::text[]))))
            GROUP BY p.span_id
            ORDER BY CASE WHEN @first::bool THEN min(p.started_at) END ASC NULLS LAST,
                     CASE WHEN NOT @first::bool THEN max(p.started_at) END DESC NULLS LAST,
                     CASE WHEN @first::bool THEN min(p.seq) END ASC,
                     CASE WHEN NOT @first::bool THEN max(p.seq) END DESC,
                     p.span_id
            LIMIT 1)
          AND ((s.location = 'span' AND (lower(s.key) = ANY(@keys::text[]) OR lower(s.key) ~ ANY(@key_patterns::text[])))
               OR (s.location IN ('span', 'status') AND s.key = @omitted_key::text)
               OR (s.location = 'event' AND lower(s.key) = ANY(@event_keys::text[])))
      ) AS g) AS m) AS k
  JOIN span_text t ON t.id = k.id AND t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
  LEFT JOIN LATERAL (
    SELECT count(*) AS n, count(c.hash) AS found, coalesce(sum(octet_length(c.value)), 0) AS size
    FROM unnest(t.content_hashes) WITH ORDINALITY AS h(hash, ord)
    LEFT JOIN span_text_content c ON c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
      AND c.hash = h.hash
    -- Of a list of messages longer than tail, from the first content of its last tail messages on.
    WHERE h.ord >= CASE
      WHEN lower(t.key) = ANY(@list_keys::text[])
           AND cardinality(t.content_hashes) - 2 * (lower(t.key) = ANY(@wrapped_keys::text[]) AND cardinality(t.content_hashes) > 2)::int > @tail::bigint
      THEN cardinality(t.content_hashes) - (lower(t.key) = ANY(@wrapped_keys::text[]) AND cardinality(t.content_hashes) > 2)::int + 1 - @tail::bigint
      ELSE 1 END
  ) AS p ON true
  LEFT JOIN span_text_content f ON f.tenant_id = @tenant_id AND f.project_id = @project_id AND f.environment_id = @environment_id
    AND f.hash = t.content_hashes[1]
  WHERE k.back <= @tail::bigint
  -- OFFSET 0 keeps the planner from flattening this subquery: on stale statistics that plan reads it once per row.
  OFFSET 0
  ) AS r ON true
ORDER BY turn, r.seq, r.id;

-- name: ThinkingRows :many
-- For each of some turns, the text rows of the outputs of its spans that hold reasoning or name it (a live value of
-- theirs is or names reasoning, a content of a split value too), first start first. The rows of one message (the rows of an
-- indexed message) all come when one of them names it, and row_limit counts values. Each row is matched once. wanted is
-- [{"turn", "trace_id", "span_ids"}].
WITH found AS (
  SELECT w.turn::text AS turn, r.*
  FROM jsonb_to_recordset(@wanted::jsonb) AS w(turn text, trace_id text, span_ids text[])
  JOIN LATERAL (
    SELECT x.id, x.seq, x.trace_id, x.span_id, x.location, x.position, x.key, x.bytes, x.truncated, x.received_at, x.omitted_keys, x.started_at,
           ((x.value IS NOT NULL OR (x.content_hashes IS NOT NULL AND p.found = p.n)) AND x.received_at >= @live_from)::bool AS live,
           (x.expired_at IS NOT NULL OR p.found < p.n
            OR ((x.value IS NOT NULL OR x.content_hashes IS NOT NULL) AND x.received_at < @live_from))::bool AS expired,
           coalesce(cardinality(x.content_hashes), 0)::int AS contents, p.object::bool AS object,
           (coalesce(octet_length(x.value), 0) + p.size)::int AS stored,
           bool_or(lower(x.key) = 'ai.response.reasoning' OR x.value ILIKE ANY (ARRAY['%reasoning%', '%thinking%', '%thought%'])
             OR p.names)
             OVER (PARTITION BY x.seq, x.location, x.position, regexp_replace(lower(x.key), '^((llm[.]output_messages|gen_ai[.]completion)[.][0-9]+)[.].*$', '\1')) AS named
    FROM span_text x
    LEFT JOIN LATERAL (
      SELECT count(*) AS n, count(c.hash) AS found, coalesce(sum(octet_length(c.value)), 0) AS size,
             bool_or(c.value ILIKE ANY (ARRAY['%reasoning%', '%thinking%', '%thought%'])) AS names,
             coalesce(bool_or(h.ord = 1 AND left(c.value, 1) = '{'), false) AS object
      FROM unnest(x.content_hashes) WITH ORDINALITY AS h(hash, ord)
      LEFT JOIN span_text_content c ON c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
        AND c.hash = h.hash
    ) AS p ON true
    WHERE x.tenant_id = @tenant_id AND x.project_id = @project_id AND x.environment_id = @environment_id
      AND x.trace_id = w.trace_id AND x.span_id = ANY(w.span_ids) AND x.received_at >= @floor AND x.received_at >= @live_from
      AND ((x.location = 'span' AND (lower(x.key) = ANY(@keys::text[]) OR lower(x.key) ~ @key_pattern::text))
           OR (x.location = 'event' AND lower(x.key) = ANY(@event_keys::text[])))
  ) AS r ON r.named
), numbered AS (
  SELECT f.*, row_number() OVER (PARTITION BY f.turn ORDER BY f.started_at ASC NULLS LAST, f.seq ASC, f.id) AS value_no
  FROM found f
)
SELECT n.turn, n.id, n.seq, n.trace_id, n.span_id, n.location, n.position, n.key, n.bytes, n.truncated,
       n.received_at, n.omitted_keys, n.live, n.expired, n.contents, n.object, n.stored, ''::text AS value
FROM numbered n
WHERE n.value_no <= @row_limit::bigint
ORDER BY n.turn, n.started_at ASC NULLS LAST, n.seq ASC, n.id;

-- name: TextValues :many
-- The values of live text rows, one row per wanted value and content, each piece cut to what its reader sends. wanted is
-- [{"id", "chars", "from_ord", "comma_from", "comma_to", "opening", "closing"}]: id is the row and chars the characters
-- sent of the whole value, or null for all; a value that can be messages in JSON comes whole when chars is negative. The
-- rest says how the contents of a split value make it (spantext.LayoutOf). size is the bytes of the start a reader sends,
-- counted in the database; with sizes_only no value is read out.
SELECT w.id::bigint AS id,
       (CASE WHEN @sizes_only::bool THEN ''
             WHEN w.chars IS NULL THEN p.piece
             WHEN w.chars < 0 AND (p.ord > w.from_ord OR p.piece ~ '^\s*[\[{"]') THEN p.piece
             ELSE left(p.piece, greatest(abs(w.chars) - p.before, 0)::int) END)::text AS value,
       coalesce(octet_length(left(p.piece, greatest(abs(w.chars) - p.before, 0)::int)), 0)::int AS size
FROM jsonb_to_recordset(@wanted::jsonb) AS w(id bigint, chars int, from_ord int, comma_from int, comma_to int, opening text, closing text)
CROSS JOIN LATERAL (
  SELECT q.ord, q.piece, (sum(char_length(q.piece)) OVER (ORDER BY q.ord) - char_length(q.piece))::bigint AS before
  FROM (
    SELECT coalesce(h.ord, 1) AS ord,
           (CASE WHEN coalesce(h.ord, 1) = w.from_ord THEN w.opening ELSE '' END
            || CASE WHEN h.ord BETWEEN w.comma_from AND w.comma_to THEN ',' ELSE '' END
            || coalesce(c.value, t.value)
            || CASE WHEN coalesce(h.ord, 1) = coalesce(cardinality(t.content_hashes), 1) THEN w.closing ELSE '' END) AS piece
    FROM span_text t
    LEFT JOIN LATERAL unnest(t.content_hashes) WITH ORDINALITY AS h(hash, ord) ON true
    LEFT JOIN span_text_content c ON c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id
      AND c.hash = h.hash
    WHERE t.tenant_id = @tenant_id AND t.project_id = @project_id AND t.environment_id = @environment_id
      AND t.id = w.id AND coalesce(h.ord, 1) >= w.from_ord AND coalesce(t.value, c.value) IS NOT NULL
      AND t.received_at >= @live_from AND t.received_at >= @floor
  ) AS q) AS p
ORDER BY w.id, p.ord;

-- name: IssueCountConversations :one
-- How many conversations the filters match (a conversation list with no page and no kind). The agent filter asks for the
-- exact turn spans of the agent (no sub-agent), not the superset the list narrows with.
with recursive ag as (
  select m.trace_id, m.span_id, m.parent_span_id from span m
  where @has_agent::bool and m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id and m.received_at >= @received_floor
    and m.turn_kind = 'agent' and coalesce(m.agent_name, m.agent_key) = @agent::text),
ag_up(trace_id, span_id, next, state, depth) as (
  select a.trace_id, a.span_id, a.parent_span_id, 0, 0 from ag a where a.parent_span_id is not null
  union all
  select u.trace_id, u.span_id, p.parent_span_id,
         case when p.turn_kind = 'agent' or p.tool_kind is not null then 1
              when p.step_name is not null then 2 else 0 end,
         u.depth + 1
  from ag_up u cross join lateral (
    select p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    from span p
    where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id
      and p.received_at >= @received_floor
      and p.trace_id = u.trace_id and p.span_id = u.next
    order by p.seq desc nulls last limit 1) p
  where u.state = 0 and u.next is not null and u.depth < 32),
ag_roots as (select distinct trace_id, span_id from ag_up where state = 1),
ag_traces as (
  select distinct a.trace_id from ag a
  where not exists (select 1 from ag_roots r where r.trace_id = a.trace_id and r.span_id = a.span_id))
select count(*)::bigint as n from (select k.conversation_key, min(k.first_seen) as first_seen, max(k.last_seen) as last_seen
  from (
    select s.conversation_key, min(s.started_at) as first_seen,
           max(case when @active::bool then coalesce(s.ended_at, s.started_at) else s.started_at end) as last_seen
    from span s
    where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id and s.conversation_key is not null and s.received_at >= @received_floor
      and (sqlc.narg('keys')::text[] is null or s.conversation_key = any(sqlc.narg('keys')::text[]))
      and (not @has_agent::bool or s.trace_id in (select trace_id from ag_traces))
      and (not @has_user::bool or s.trace_id in (select m.trace_id from span m
        where m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id and m.received_at >= @received_floor and m.end_user_ref = @end_user::text))
      and (not @has_document::bool or s.trace_id in (select c.trace_id from span c join span_document d on d.span_id = c.id
        where c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id and c.received_at >= @received_floor
          and d.kind = 'chunk' and not d.dropped and d.declared ->> 'ctxflow.source_id' = @document::text))
    group by s.conversation_key) k
  group by k.conversation_key
  having case when @active::bool then max(k.last_seen) >= @from_at::timestamptz else min(k.first_seen) >= @from_at::timestamptz end
     and min(k.first_seen) < @to_at::timestamptz) c;

-- name: IssueCountStale :one
-- Of the conversations that match the filters, how many hold a turn of the stale traces (the traces the lineage of the
-- window found stale), with the agent filter on the turn.
with recursive ag as (
  select m.trace_id, m.span_id, m.parent_span_id from span m
  where @has_agent::bool and m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id and m.received_at >= @received_floor
    and m.turn_kind = 'agent' and coalesce(m.agent_name, m.agent_key) = @agent::text),
ag_up(trace_id, span_id, next, state, depth) as (
  select a.trace_id, a.span_id, a.parent_span_id, 0, 0 from ag a where a.parent_span_id is not null
  union all
  select u.trace_id, u.span_id, p.parent_span_id,
         case when p.turn_kind = 'agent' or p.tool_kind is not null then 1
              when p.step_name is not null then 2 else 0 end,
         u.depth + 1
  from ag_up u cross join lateral (
    select p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    from span p
    where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id
      and p.received_at >= @received_floor
      and p.trace_id = u.trace_id and p.span_id = u.next
    order by p.seq desc nulls last limit 1) p
  where u.state = 0 and u.next is not null and u.depth < 32),
ag_roots as (select distinct trace_id, span_id from ag_up where state = 1),
ag_traces as (
  select distinct a.trace_id from ag a
  where not exists (select 1 from ag_roots r where r.trace_id = a.trace_id and r.span_id = a.span_id)),
agw as (
  select m.trace_id, m.span_id, m.parent_span_id from span m
  where @has_agent::bool and m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id and m.received_at >= @received_floor and m.received_at >= @range_from::timestamptz and m.received_at < @range_to::timestamptz
    and m.turn_kind = 'agent' and coalesce(m.agent_name, m.agent_key) = @agent::text),
agw_up(trace_id, span_id, next, state, depth) as (
  select a.trace_id, a.span_id, a.parent_span_id, 0, 0 from agw a where a.parent_span_id is not null
  union all
  select u.trace_id, u.span_id, p.parent_span_id,
         case when p.turn_kind = 'agent' or p.tool_kind is not null then 1
              when p.step_name is not null then 2 else 0 end,
         u.depth + 1
  from agw_up u cross join lateral (
    select p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    from span p
    where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id
      and p.received_at >= @received_floor
      and p.trace_id = u.trace_id and p.span_id = u.next
    order by p.seq desc nulls last limit 1) p
  where u.state = 0 and u.next is not null and u.depth < 32),
agw_roots as (select distinct trace_id, span_id from agw_up where state = 1),
agw_traces as (
  select distinct a.trace_id from agw a
  where not exists (select 1 from agw_roots r where r.trace_id = a.trace_id and r.span_id = a.span_id)),
act as materialized (
  select distinct on (s.trace_id, s.span_id)
     s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
     s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref,
     s.agent_name, s.agent_key, s.service_name, s.ended_at, s.tool_side, s.tool_remote,
     s.pair_id, s.status, s.tool_status, s.tenant_id, s.project_id, s.environment_id
  from span s
  where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id and s.received_at >= @range_from::timestamptz and s.received_at < @range_to::timestamptz
    and s.received_at >= @received_floor
    and s.trace_id = any(@stale_traces::text[])
    and (not @has_agent::bool or s.trace_id in (select trace_id from agw_traces))
    and (s.turn_kind = 'agent' or s.llm_operation is not null or s.tool_name is not null or s.tool_kind is not null)
  order by s.trace_id, s.span_id, s.seq desc),
act_ag as (select a.trace_id, a.span_id, a.parent_span_id from act a where a.turn_kind = 'agent'),
act_ag_up(trace_id, span_id, next, state, depth) as (
  select a.trace_id, a.span_id, a.parent_span_id, 0, 0 from act_ag a where a.parent_span_id is not null
  union all
  select u.trace_id, u.span_id, p.parent_span_id,
         case when p.turn_kind = 'agent' or p.tool_kind is not null then 1
              when p.step_name is not null then 2 else 0 end,
         u.depth + 1
  from act_ag_up u cross join lateral (
    select p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    from span p
    where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id
      and p.received_at >= @received_floor
      and p.trace_id = u.trace_id and p.span_id = u.next
    order by p.seq desc nulls last limit 1) p
  where u.state = 0 and u.next is not null and u.depth < 32),
act_ag_roots as (select distinct trace_id, span_id from act_ag_up where state = 1),
agent_turn as (
  select a.trace_id, a.span_id as turn_span, a.started_at, coalesce(a.agent_name, a.agent_key) as agent,
         false as trace_turn, a.span_id as ref_span, a.agent_name
  from act a
  left join act p on p.trace_id = a.trace_id and p.span_id = a.parent_span_id
                 and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null)
  where a.turn_kind = 'agent' and p.span_id is null
    and not exists (select 1 from act_ag_roots r where r.trace_id = a.trace_id and r.span_id = a.span_id)),
turns as materialized (
  select * from agent_turn
  union all
  select a.trace_id, null::text, min(a.started_at), null::text, true,
         (array_agg(a.span_id order by (a.parent_span_id is not null), a.started_at nulls last, a.span_id))[1],
         null::text
  from act a group by a.trace_id
  having not exists (select 1 from agent_turn t where t.trace_id = a.trace_id)),
raw_calls as (
  select distinct on (a.id) a.id, a.trace_id, a.span_id, a.parent_span_id, a.started_at, a.ended_at as ended_at,
         coalesce(a.tool_kind, 'tool') as kind, coalesce(a.tool_name, 'unknown') as name,
         coalesce(a.tool_side, 'client') as side, coalesce(a.tool_remote, false) as remote, a.pair_id,
         coalesce(a.tool_status, a.status) as status, t.turn_span, t.agent,
         (coalesce(a.tool_kind, 'tool') = 'tool' or (coalesce(a.tool_kind, 'tool') = 'retrieval' and a.tool_name is not null and a.tool_name <> 'retrieval')) as is_tool
  from act a join turns t on t.trace_id = a.trace_id
  where a.tool_name is not null or a.tool_kind is not null
  order by a.id, (t.turn_span is not null and t.started_at <= a.started_at) desc, t.started_at desc nulls last),
pair_twin_raw as materialized (
      select distinct on (s.trace_id, s.span_id) s.trace_id, s.span_id, c.span_id as client_span_id
      from raw_calls s
      join raw_calls c on c.trace_id = s.trace_id and (c.side = 'client' and c.pair_id is null and c.span_id <> s.span_id
        and (c.span_id = s.parent_span_id
          or (coalesce(c.name, 'unknown') = coalesce(s.name, 'unknown')
            and c.started_at <= s.started_at and c.ended_at >= s.ended_at)))
      where s.side = 'server' and s.pair_id is null
      order by s.trace_id, s.span_id, (c.span_id = s.parent_span_id) desc, c.started_at desc nulls last, c.span_id),
    pair_twin_transport as materialized (
      select t.trace_id, t.span_id, h.span_id as client_span_id, h.pair_id as host_pair_id,
             t.pair_id as pair_id
      from raw_calls t join raw_calls h on h.trace_id = t.trace_id and (coalesce(t.side, 'client') = 'client'
        and coalesce(t.name, 'unknown') = 'unknown'
        and coalesce(h.side, 'client') = 'client'
        and h.span_id = t.parent_span_id
        and h.span_id <> t.span_id)),
    pair_twin_partner as materialized (
      select distinct on (p.trace_id, p.span_id) p.trace_id, p.span_id, t.client_span_id, t.host_pair_id
      from pair_twin_transport t
      join raw_calls p on p.trace_id = t.trace_id and p.pair_id = t.pair_id and p.span_id <> t.span_id
      where t.pair_id is not null
        and not exists (select 1 from pair_twin_transport x where x.trace_id = p.trace_id and x.span_id = p.span_id)
      order by p.trace_id, p.span_id, t.span_id),
    pair_twin as materialized (
      select r.trace_id, r.span_id, coalesce(t.client_span_id, r.client_span_id) as client_span_id,
             case when t.client_span_id is not null then t.host_pair_id end as host_pair_id
      from pair_twin_raw r left join pair_twin_transport t on t.trace_id = r.trace_id and t.span_id = r.client_span_id
      union all
      select trace_id, span_id, client_span_id, host_pair_id from pair_twin_transport
      union all
      select trace_id, span_id, client_span_id, host_pair_id from pair_twin_partner),
keyed_calls as (
  select c.*,
         (case when w.client_span_id is not null
                    then coalesce('pair:' || w.host_pair_id, 'call:' || w.client_span_id)
                   when c.pair_id is not null then 'pair:' || c.pair_id
                   else 'call:' || c.span_id end) as lkey
  from raw_calls c left join pair_twin w on w.trace_id = c.trace_id and w.span_id = c.span_id),
calls as materialized (
  select c.*, bool_or(c.side = 'server') over (partition by c.trace_id, c.turn_span, c.lkey) as has_server_twin
  from keyed_calls c),
trace_facts as materialized (
  select a.trace_id, min(a.conversation_key) as conv, bool_or(a.end_user_ref is not null) as has_user
  from act a group by a.trace_id),
tstat as (
  select t.trace_id, t.turn_span, t.started_at, t.agent, t.trace_turn, t.ref_span, t.agent_name,
         coalesce(bool_or(c.kind = 'retrieval'), false) as has_retrieval,
         coalesce(bool_or(c.is_tool), false) as has_action,
         coalesce(bool_or(c.side = 'client'), false) as has_client,
         coalesce(bool_or(c.side = 'client' and c.remote and not c.has_server_twin), false) as has_unlinked,
         coalesce(bool_or(c.status = 'error'), false) as has_failed,
         f.conv, f.conv is not null as has_conversation, f.has_user
  from turns t
  left join calls c on c.trace_id = t.trace_id and c.turn_span is not distinct from t.turn_span
  join trace_facts f on f.trace_id = t.trace_id
  group by t.trace_id, t.turn_span, t.started_at, t.agent, t.trace_turn, t.ref_span, t.agent_name,
           f.conv, f.has_user),
conv as (select conversation_key from (select k.conversation_key, min(k.first_seen) as first_seen, max(k.last_seen) as last_seen
  from (
    select s.conversation_key, min(s.started_at) as first_seen,
           max(case when @active::bool then coalesce(s.ended_at, s.started_at) else s.started_at end) as last_seen
    from span s
    where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id and s.conversation_key is not null and s.received_at >= @received_floor
      and (sqlc.narg('keys')::text[] is null or s.conversation_key = any(sqlc.narg('keys')::text[]))
      and (not @has_agent::bool or s.trace_id in (select trace_id from ag_traces))
      and (not @has_user::bool or s.trace_id in (select m.trace_id from span m
        where m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id and m.received_at >= @received_floor and m.end_user_ref = @end_user::text))
      and (not @has_document::bool or s.trace_id in (select c.trace_id from span c join span_document d on d.span_id = c.id
        where c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id and c.received_at >= @received_floor
          and d.kind = 'chunk' and not d.dropped and d.declared ->> 'ctxflow.source_id' = @document::text))
    group by s.conversation_key) k
  group by k.conversation_key
  having case when @active::bool then max(k.last_seen) >= @from_at::timestamptz else min(k.first_seen) >= @from_at::timestamptz end
     and min(k.first_seen) < @to_at::timestamptz) c)
select count(distinct t.conv)::bigint as n from tstat t
  where t.conv in (select conversation_key from conv) and (not @has_agent::bool or t.agent = @agent::text);

-- name: IssueCountKinds :many
-- Of the conversations that match the filters, how many have at least one omission of each kind that SQL can count
-- (no_retrieval, tool_failed, retrieval_failed), from the turns of the window.
with recursive ag as (
  select m.trace_id, m.span_id, m.parent_span_id from span m
  where @has_agent::bool and m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id and m.received_at >= @received_floor
    and m.turn_kind = 'agent' and coalesce(m.agent_name, m.agent_key) = @agent::text),
ag_up(trace_id, span_id, next, state, depth) as (
  select a.trace_id, a.span_id, a.parent_span_id, 0, 0 from ag a where a.parent_span_id is not null
  union all
  select u.trace_id, u.span_id, p.parent_span_id,
         case when p.turn_kind = 'agent' or p.tool_kind is not null then 1
              when p.step_name is not null then 2 else 0 end,
         u.depth + 1
  from ag_up u cross join lateral (
    select p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    from span p
    where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id
      and p.received_at >= @received_floor
      and p.trace_id = u.trace_id and p.span_id = u.next
    order by p.seq desc nulls last limit 1) p
  where u.state = 0 and u.next is not null and u.depth < 32),
ag_roots as (select distinct trace_id, span_id from ag_up where state = 1),
ag_traces as (
  select distinct a.trace_id from ag a
  where not exists (select 1 from ag_roots r where r.trace_id = a.trace_id and r.span_id = a.span_id)),
agw as (
  select m.trace_id, m.span_id, m.parent_span_id from span m
  where @has_agent::bool and m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id and m.received_at >= @received_floor and m.received_at >= @range_from::timestamptz and m.received_at < @range_to::timestamptz
    and m.turn_kind = 'agent' and coalesce(m.agent_name, m.agent_key) = @agent::text),
agw_up(trace_id, span_id, next, state, depth) as (
  select a.trace_id, a.span_id, a.parent_span_id, 0, 0 from agw a where a.parent_span_id is not null
  union all
  select u.trace_id, u.span_id, p.parent_span_id,
         case when p.turn_kind = 'agent' or p.tool_kind is not null then 1
              when p.step_name is not null then 2 else 0 end,
         u.depth + 1
  from agw_up u cross join lateral (
    select p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    from span p
    where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id
      and p.received_at >= @received_floor
      and p.trace_id = u.trace_id and p.span_id = u.next
    order by p.seq desc nulls last limit 1) p
  where u.state = 0 and u.next is not null and u.depth < 32),
agw_roots as (select distinct trace_id, span_id from agw_up where state = 1),
agw_traces as (
  select distinct a.trace_id from agw a
  where not exists (select 1 from agw_roots r where r.trace_id = a.trace_id and r.span_id = a.span_id)),
act as materialized (
  select distinct on (s.trace_id, s.span_id)
     s.id, s.trace_id, s.span_id, s.parent_span_id, s.started_at, s.turn_kind,
     s.tool_name, s.tool_kind, s.conversation_key, s.end_user_ref,
     s.agent_name, s.agent_key, s.service_name, s.ended_at, s.tool_side, s.tool_remote,
     s.pair_id, s.status, s.tool_status, s.tenant_id, s.project_id, s.environment_id
  from span s
  where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id and s.received_at >= @range_from::timestamptz and s.received_at < @range_to::timestamptz
    and s.received_at >= @received_floor
    and (not @has_agent::bool or s.trace_id in (select trace_id from agw_traces))
    and (s.turn_kind = 'agent' or s.llm_operation is not null or s.tool_name is not null or s.tool_kind is not null)
  order by s.trace_id, s.span_id, s.seq desc),
act_ag as (select a.trace_id, a.span_id, a.parent_span_id from act a where a.turn_kind = 'agent'),
act_ag_up(trace_id, span_id, next, state, depth) as (
  select a.trace_id, a.span_id, a.parent_span_id, 0, 0 from act_ag a where a.parent_span_id is not null
  union all
  select u.trace_id, u.span_id, p.parent_span_id,
         case when p.turn_kind = 'agent' or p.tool_kind is not null then 1
              when p.step_name is not null then 2 else 0 end,
         u.depth + 1
  from act_ag_up u cross join lateral (
    select p.parent_span_id, p.turn_kind, p.tool_kind, p.step_name
    from span p
    where p.tenant_id = @tenant_id and p.project_id = @project_id and p.environment_id = @environment_id
      and p.received_at >= @received_floor
      and p.trace_id = u.trace_id and p.span_id = u.next
    order by p.seq desc nulls last limit 1) p
  where u.state = 0 and u.next is not null and u.depth < 32),
act_ag_roots as (select distinct trace_id, span_id from act_ag_up where state = 1),
agent_turn as (
  select a.trace_id, a.span_id as turn_span, a.started_at, coalesce(a.agent_name, a.agent_key) as agent,
         false as trace_turn, a.span_id as ref_span, a.agent_name
  from act a
  left join act p on p.trace_id = a.trace_id and p.span_id = a.parent_span_id
                 and (p.turn_kind = 'agent' or p.tool_name is not null or p.tool_kind is not null)
  where a.turn_kind = 'agent' and p.span_id is null
    and not exists (select 1 from act_ag_roots r where r.trace_id = a.trace_id and r.span_id = a.span_id)),
turns as materialized (
  select * from agent_turn
  union all
  select a.trace_id, null::text, min(a.started_at), null::text, true,
         (array_agg(a.span_id order by (a.parent_span_id is not null), a.started_at nulls last, a.span_id))[1],
         null::text
  from act a group by a.trace_id
  having not exists (select 1 from agent_turn t where t.trace_id = a.trace_id)),
raw_calls as (
  select distinct on (a.id) a.id, a.trace_id, a.span_id, a.parent_span_id, a.started_at, a.ended_at as ended_at,
         coalesce(a.tool_kind, 'tool') as kind, coalesce(a.tool_name, 'unknown') as name,
         coalesce(a.tool_side, 'client') as side, coalesce(a.tool_remote, false) as remote, a.pair_id,
         coalesce(a.tool_status, a.status) as status, t.turn_span, t.agent,
         (coalesce(a.tool_kind, 'tool') = 'tool' or (coalesce(a.tool_kind, 'tool') = 'retrieval' and a.tool_name is not null and a.tool_name <> 'retrieval')) as is_tool
  from act a join turns t on t.trace_id = a.trace_id
  where a.tool_name is not null or a.tool_kind is not null
  order by a.id, (t.turn_span is not null and t.started_at <= a.started_at) desc, t.started_at desc nulls last),
pair_twin_raw as materialized (
      select distinct on (s.trace_id, s.span_id) s.trace_id, s.span_id, c.span_id as client_span_id
      from raw_calls s
      join raw_calls c on c.trace_id = s.trace_id and (c.side = 'client' and c.pair_id is null and c.span_id <> s.span_id
        and (c.span_id = s.parent_span_id
          or (coalesce(c.name, 'unknown') = coalesce(s.name, 'unknown')
            and c.started_at <= s.started_at and c.ended_at >= s.ended_at)))
      where s.side = 'server' and s.pair_id is null
      order by s.trace_id, s.span_id, (c.span_id = s.parent_span_id) desc, c.started_at desc nulls last, c.span_id),
    pair_twin_transport as materialized (
      select t.trace_id, t.span_id, h.span_id as client_span_id, h.pair_id as host_pair_id,
             t.pair_id as pair_id
      from raw_calls t join raw_calls h on h.trace_id = t.trace_id and (coalesce(t.side, 'client') = 'client'
        and coalesce(t.name, 'unknown') = 'unknown'
        and coalesce(h.side, 'client') = 'client'
        and h.span_id = t.parent_span_id
        and h.span_id <> t.span_id)),
    pair_twin_partner as materialized (
      select distinct on (p.trace_id, p.span_id) p.trace_id, p.span_id, t.client_span_id, t.host_pair_id
      from pair_twin_transport t
      join raw_calls p on p.trace_id = t.trace_id and p.pair_id = t.pair_id and p.span_id <> t.span_id
      where t.pair_id is not null
        and not exists (select 1 from pair_twin_transport x where x.trace_id = p.trace_id and x.span_id = p.span_id)
      order by p.trace_id, p.span_id, t.span_id),
    pair_twin as materialized (
      select r.trace_id, r.span_id, coalesce(t.client_span_id, r.client_span_id) as client_span_id,
             case when t.client_span_id is not null then t.host_pair_id end as host_pair_id
      from pair_twin_raw r left join pair_twin_transport t on t.trace_id = r.trace_id and t.span_id = r.client_span_id
      union all
      select trace_id, span_id, client_span_id, host_pair_id from pair_twin_transport
      union all
      select trace_id, span_id, client_span_id, host_pair_id from pair_twin_partner),
keyed_calls as (
  select c.*,
         (case when w.client_span_id is not null
                    then coalesce('pair:' || w.host_pair_id, 'call:' || w.client_span_id)
                   when c.pair_id is not null then 'pair:' || c.pair_id
                   else 'call:' || c.span_id end) as lkey
  from raw_calls c left join pair_twin w on w.trace_id = c.trace_id and w.span_id = c.span_id),
calls as materialized (
  select c.*, bool_or(c.side = 'server') over (partition by c.trace_id, c.turn_span, c.lkey) as has_server_twin
  from keyed_calls c),
trace_facts as materialized (
  select a.trace_id, min(a.conversation_key) as conv, bool_or(a.end_user_ref is not null) as has_user
  from act a group by a.trace_id),
tstat as (
  select t.trace_id, t.turn_span, t.started_at, t.agent, t.trace_turn, t.ref_span, t.agent_name,
         coalesce(bool_or(c.kind = 'retrieval'), false) as has_retrieval,
         coalesce(bool_or(c.is_tool), false) as has_action,
         coalesce(bool_or(c.side = 'client'), false) as has_client,
         coalesce(bool_or(c.side = 'client' and c.remote and not c.has_server_twin), false) as has_unlinked,
         coalesce(bool_or(c.status = 'error'), false) as has_failed,
         f.conv, f.conv is not null as has_conversation, f.has_user
  from turns t
  left join calls c on c.trace_id = t.trace_id and c.turn_span is not distinct from t.turn_span
  join trace_facts f on f.trace_id = t.trace_id
  group by t.trace_id, t.turn_span, t.started_at, t.agent, t.trace_turn, t.ref_span, t.agent_name,
           f.conv, f.has_user),
conv as (select conversation_key from (select k.conversation_key, min(k.first_seen) as first_seen, max(k.last_seen) as last_seen
  from (
    select s.conversation_key, min(s.started_at) as first_seen,
           max(case when @active::bool then coalesce(s.ended_at, s.started_at) else s.started_at end) as last_seen
    from span s
    where s.tenant_id = @tenant_id AND s.project_id = @project_id AND s.environment_id = @environment_id and s.conversation_key is not null and s.received_at >= @received_floor
      and (sqlc.narg('keys')::text[] is null or s.conversation_key = any(sqlc.narg('keys')::text[]))
      and (not @has_agent::bool or s.trace_id in (select trace_id from ag_traces))
      and (not @has_user::bool or s.trace_id in (select m.trace_id from span m
        where m.tenant_id = @tenant_id AND m.project_id = @project_id AND m.environment_id = @environment_id and m.received_at >= @received_floor and m.end_user_ref = @end_user::text))
      and (not @has_document::bool or s.trace_id in (select c.trace_id from span c join span_document d on d.span_id = c.id
        where c.tenant_id = @tenant_id AND c.project_id = @project_id AND c.environment_id = @environment_id and c.received_at >= @received_floor
          and d.kind = 'chunk' and not d.dropped and d.declared ->> 'ctxflow.source_id' = @document::text))
    group by s.conversation_key) k
  group by k.conversation_key
  having case when @active::bool then max(k.last_seen) >= @from_at::timestamptz else min(k.first_seen) >= @from_at::timestamptz end
     and min(k.first_seen) < @to_at::timestamptz) c)
select 'no_retrieval'::text as kind, count(distinct t.conv)::bigint as n from tstat t
  where t.conv in (select conversation_key from conv)
    and not t.has_action and (not t.has_retrieval and not t.has_unlinked
  and (not t.trace_turn or t.has_client)
  and (t.agent is null or t.agent in (select r.agent from tstat r where r.has_retrieval and r.agent is not null))) and (not @has_agent::bool or t.agent = @agent::text)
union all select 'tool_failed', count(distinct f.conv)::bigint from (
  select t.conv from calls c join tstat t on t.trace_id = c.trace_id and t.turn_span is not distinct from c.turn_span
  where t.conv in (select conversation_key from conv) and (not @has_agent::bool or c.agent = @agent::text)
  group by t.conv, c.trace_id, c.turn_span, c.lkey having bool_or(c.is_tool and c.status = 'error')) f
union all select 'retrieval_failed', count(distinct f.conv)::bigint from (
  select t.conv from calls c join tstat t on t.trace_id = c.trace_id and t.turn_span is not distinct from c.turn_span
  where t.conv in (select conversation_key from conv) and (not @has_agent::bool or c.agent = @agent::text)
  group by t.conv, c.trace_id, c.turn_span, c.lkey having bool_or(c.status = 'error') and not bool_or(c.is_tool)) f;
