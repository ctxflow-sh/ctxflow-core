-- name: UpsertSpans :many
-- Writes the span rows of a batch, in the order of rows: a JSON array of objects keyed by column name (the columns of
-- span that the projection fills, with seq). A row of the same (chain, seq) that exists is refreshed in every column but
-- its identity. Returns the id of each row with its seq.
INSERT INTO span (
  tenant_id, project_id, environment_id, seq, trace_id, span_id, trace_ref, span_ref, parent_span_id, name, kind,
  service_name, scope_name, scope_version, started_at, ended_at, received_at, duration_ms, status, conversation_key,
  conversation_title, end_user_ref, agent_key, runtime, llm_provider, llm_model, llm_tokens_in, llm_tokens_out,
  llm_tokens_cache_read, llm_tokens_cache_write, llm_tokens_reasoning, tool_name, tool_kind, tool_side, tool_call_id,
  tool_remote, tool_server, tool_declared_op, app_protocol, app_operation, app_host, app_port, app_target,
  app_target_template, app_system, app_status_code, app_access, step_name, step_attempt, step_derivation, step_status,
  pipeline_ref, pipeline_name, pipeline_parent_ref, step_version_label, step_version_hash, obs_op, obs_level,
  obs_event_id, obs_observed_at, obs_since, obs_poll_interval_s, obs_config_version, obs_resync, obs_version,
  obs_index_name, obs_chunk_id, obs_text_hash, obs_source_name, obs_source_id, obs_source_version, obs_source_hash,
  obs_source_kind, obs_etag, obs_last_modified, obs_size, obs_id_mode, obs_chunker_version, obs_embed_model,
  obs_data_source, agent_name, turn_kind, turn_status, turn_confidence, turn_adapter, llm_operation, llm_confidence,
  transport_dialect, tool_status, tool_confidence, tool_adapter, tool_side_inferred, pair_id, app_scheme, app_side,
  app_template_derived, app_server, app_declared_op, app_access_basis, app_protocol_call, app_graphql_type,
  app_status, app_adapter, step_kind, step_source_id, step_id_mode, step_chunker_version, step_embed_model,
  step_truncated, step_ignored, obs_kind, conversation_ref, selection_name, selection_reason, selection_received,
  step_source_modified_at, prompt_name, prompt_version
)
SELECT
  @tenant_id, @project_id, @environment_id, r.seq, r.trace_id, r.span_id, r.trace_ref, r.span_ref, r.parent_span_id,
  r.name, r.kind, r.service_name, r.scope_name, r.scope_version, r.started_at, r.ended_at, r.received_at,
  r.duration_ms, r.status, r.conversation_key, r.conversation_title, r.end_user_ref, r.agent_key, r.runtime,
  r.llm_provider, r.llm_model, r.llm_tokens_in, r.llm_tokens_out, r.llm_tokens_cache_read, r.llm_tokens_cache_write,
  r.llm_tokens_reasoning, r.tool_name, r.tool_kind, r.tool_side, r.tool_call_id, r.tool_remote, r.tool_server,
  r.tool_declared_op, r.app_protocol, r.app_operation, r.app_host, r.app_port, r.app_target, r.app_target_template,
  r.app_system, r.app_status_code, r.app_access, r.step_name, r.step_attempt, r.step_derivation, r.step_status,
  r.pipeline_ref, r.pipeline_name, r.pipeline_parent_ref, r.step_version_label, r.step_version_hash, r.obs_op,
  r.obs_level, r.obs_event_id, r.obs_observed_at, r.obs_since, r.obs_poll_interval_s, r.obs_config_version,
  r.obs_resync, r.obs_version, r.obs_index_name, r.obs_chunk_id, r.obs_text_hash, r.obs_source_name, r.obs_source_id,
  r.obs_source_version, r.obs_source_hash, r.obs_source_kind, r.obs_etag, r.obs_last_modified, r.obs_size,
  r.obs_id_mode, r.obs_chunker_version, r.obs_embed_model, r.obs_data_source, r.agent_name, r.turn_kind,
  r.turn_status, r.turn_confidence, r.turn_adapter, r.llm_operation, r.llm_confidence, r.transport_dialect,
  r.tool_status, r.tool_confidence, r.tool_adapter, r.tool_side_inferred, r.pair_id, r.app_scheme, r.app_side,
  r.app_template_derived, r.app_server, r.app_declared_op, r.app_access_basis, r.app_protocol_call,
  r.app_graphql_type, r.app_status, r.app_adapter, r.step_kind, r.step_source_id, r.step_id_mode,
  r.step_chunker_version, r.step_embed_model, r.step_truncated, r.step_ignored, r.obs_kind, r.conversation_ref, r.selection_name,
  r.selection_reason, r.selection_received, r.step_source_modified_at, r.prompt_name, r.prompt_version
FROM jsonb_populate_recordset(NULL::span, @rows::jsonb) WITH ORDINALITY AS r
ORDER BY r.ordinality
ON CONFLICT (tenant_id, project_id, environment_id, seq) DO UPDATE SET
    trace_id = excluded.trace_id, span_id = excluded.span_id, trace_ref = excluded.trace_ref,
    span_ref = excluded.span_ref, parent_span_id = excluded.parent_span_id, name = excluded.name,
    kind = excluded.kind, service_name = excluded.service_name, scope_name = excluded.scope_name,
    scope_version = excluded.scope_version, started_at = excluded.started_at, ended_at = excluded.ended_at,
    received_at = excluded.received_at, duration_ms = excluded.duration_ms, status = excluded.status,
    conversation_key = excluded.conversation_key, conversation_title = excluded.conversation_title,
    end_user_ref = excluded.end_user_ref, agent_key = excluded.agent_key, runtime = excluded.runtime,
    llm_provider = excluded.llm_provider, llm_model = excluded.llm_model, llm_tokens_in = excluded.llm_tokens_in,
    llm_tokens_out = excluded.llm_tokens_out, llm_tokens_cache_read = excluded.llm_tokens_cache_read,
    llm_tokens_cache_write = excluded.llm_tokens_cache_write, llm_tokens_reasoning = excluded.llm_tokens_reasoning,
    tool_name = excluded.tool_name, tool_kind = excluded.tool_kind, tool_side = excluded.tool_side,
    tool_call_id = excluded.tool_call_id, tool_remote = excluded.tool_remote, tool_server = excluded.tool_server,
    tool_declared_op = excluded.tool_declared_op, app_protocol = excluded.app_protocol,
    app_operation = excluded.app_operation, app_host = excluded.app_host, app_port = excluded.app_port,
    app_target = excluded.app_target, app_target_template = excluded.app_target_template,
    app_system = excluded.app_system, app_status_code = excluded.app_status_code, app_access = excluded.app_access,
    step_name = excluded.step_name, step_attempt = excluded.step_attempt, step_derivation = excluded.step_derivation,
    step_status = excluded.step_status, pipeline_ref = excluded.pipeline_ref, pipeline_name = excluded.pipeline_name,
    pipeline_parent_ref = excluded.pipeline_parent_ref, step_version_label = excluded.step_version_label,
    step_version_hash = excluded.step_version_hash, obs_op = excluded.obs_op, obs_level = excluded.obs_level,
    obs_event_id = excluded.obs_event_id, obs_observed_at = excluded.obs_observed_at, obs_since = excluded.obs_since,
    obs_poll_interval_s = excluded.obs_poll_interval_s, obs_config_version = excluded.obs_config_version,
    obs_resync = excluded.obs_resync, obs_version = excluded.obs_version, obs_index_name = excluded.obs_index_name,
    obs_chunk_id = excluded.obs_chunk_id, obs_text_hash = excluded.obs_text_hash,
    obs_source_name = excluded.obs_source_name, obs_source_id = excluded.obs_source_id,
    obs_source_version = excluded.obs_source_version, obs_source_hash = excluded.obs_source_hash,
    obs_source_kind = excluded.obs_source_kind, obs_etag = excluded.obs_etag,
    obs_last_modified = excluded.obs_last_modified, obs_size = excluded.obs_size, obs_id_mode = excluded.obs_id_mode,
    obs_chunker_version = excluded.obs_chunker_version, obs_embed_model = excluded.obs_embed_model,
    obs_data_source = excluded.obs_data_source, agent_name = excluded.agent_name, turn_kind = excluded.turn_kind,
    turn_status = excluded.turn_status, turn_confidence = excluded.turn_confidence,
    turn_adapter = excluded.turn_adapter, llm_operation = excluded.llm_operation,
    llm_confidence = excluded.llm_confidence, transport_dialect = excluded.transport_dialect,
    tool_status = excluded.tool_status, tool_confidence = excluded.tool_confidence,
    tool_adapter = excluded.tool_adapter, tool_side_inferred = excluded.tool_side_inferred,
    pair_id = excluded.pair_id, app_scheme = excluded.app_scheme, app_side = excluded.app_side,
    app_template_derived = excluded.app_template_derived, app_server = excluded.app_server,
    app_declared_op = excluded.app_declared_op, app_access_basis = excluded.app_access_basis,
    app_protocol_call = excluded.app_protocol_call, app_graphql_type = excluded.app_graphql_type,
    app_status = excluded.app_status, app_adapter = excluded.app_adapter, step_kind = excluded.step_kind,
    step_source_id = excluded.step_source_id, step_id_mode = excluded.step_id_mode,
    step_chunker_version = excluded.step_chunker_version, step_embed_model = excluded.step_embed_model,
    step_truncated = excluded.step_truncated, step_ignored = excluded.step_ignored, obs_kind = excluded.obs_kind,
    conversation_ref = excluded.conversation_ref, selection_name = excluded.selection_name,
    selection_reason = excluded.selection_reason, selection_received = excluded.selection_received,
    step_source_modified_at = excluded.step_source_modified_at, prompt_name = excluded.prompt_name,
    prompt_version = excluded.prompt_version
RETURNING id, seq;

-- name: DeleteSpanDocuments :exec
DELETE FROM span_document WHERE span_id = ANY(@span_ids::bigint[]);

-- name: DeleteSpanArtifactRefs :exec
DELETE FROM span_artifact_ref WHERE span_id = ANY(@span_ids::bigint[]);

-- name: DeleteSpanArtifactPairs :exec
DELETE FROM span_artifact_pair WHERE span_id = ANY(@span_ids::bigint[]);

-- name: DeleteSpanChunks :exec
DELETE FROM span_chunk WHERE span_id = ANY(@span_ids::bigint[]);

-- name: DeleteSpanLinks :exec
DELETE FROM span_link WHERE span_id = ANY(@span_ids::bigint[]);

-- name: DeleteSpanEvents :exec
DELETE FROM span_event WHERE span_id = ANY(@span_ids::bigint[]);

-- name: InsertSpanDocuments :exec
-- The rows of the child tables below are a JSON array of objects keyed by column name, with the span id, in order.
INSERT INTO span_document (tenant_id, project_id, environment_id, span_id, rank, item_ref, score, kind, content_hash,
                           text_hash, declared, verifiable, identified, dropped)
SELECT @tenant_id, @project_id, @environment_id, r.span_id, r.rank, r.item_ref, r.score, r.kind, r.content_hash,
       r.text_hash, r.declared, r.verifiable, r.identified, r.dropped
FROM jsonb_populate_recordset(NULL::span_document, @rows::jsonb) WITH ORDINALITY AS r
ORDER BY r.ordinality;

-- name: InsertSpanArtifactRefs :exec
INSERT INTO span_artifact_ref (tenant_id, project_id, environment_id, span_id, direction, position, artifact_kind,
                               artifact_ref, version_label, version_hash)
SELECT @tenant_id, @project_id, @environment_id, r.span_id, r.direction, r.position, r.artifact_kind, r.artifact_ref,
       r.version_label, r.version_hash
FROM jsonb_populate_recordset(NULL::span_artifact_ref, @rows::jsonb) WITH ORDINALITY AS r
ORDER BY r.ordinality;

-- name: InsertSpanArtifactPairs :exec
INSERT INTO span_artifact_pair (tenant_id, project_id, environment_id, span_id, input_position, output_position)
SELECT @tenant_id, @project_id, @environment_id, r.span_id, r.input_position, r.output_position
FROM jsonb_populate_recordset(NULL::span_artifact_pair, @rows::jsonb) WITH ORDINALITY AS r
ORDER BY r.ordinality;

-- name: InsertSpanChunks :exec
INSERT INTO span_chunk (tenant_id, project_id, environment_id, span_id, position, chunk_id, text_hash)
SELECT @tenant_id, @project_id, @environment_id, r.span_id, r.position, r.chunk_id, r.text_hash
FROM jsonb_populate_recordset(NULL::span_chunk, @rows::jsonb) WITH ORDINALITY AS r
ORDER BY r.ordinality;

-- name: InsertSpanLinks :exec
INSERT INTO span_link (tenant_id, project_id, environment_id, span_id, position, linked_trace_id, linked_span_id,
                       trace_state, attributes)
SELECT @tenant_id, @project_id, @environment_id, r.span_id, r.position, r.linked_trace_id, r.linked_span_id,
       r.trace_state, r.attributes
FROM jsonb_populate_recordset(NULL::span_link, @rows::jsonb) WITH ORDINALITY AS r
ORDER BY r.ordinality;

-- name: InsertSpanEvents :exec
INSERT INTO span_event (tenant_id, project_id, environment_id, span_id, position, name, time, exception_type,
                        exception_message, attributes)
SELECT @tenant_id, @project_id, @environment_id, r.span_id, r.position, r.name, r.time, r.exception_type,
       r.exception_message, r.attributes
FROM jsonb_populate_recordset(NULL::span_event, @rows::jsonb) WITH ORDINALITY AS r
ORDER BY r.ordinality;

-- name: StoredContent :many
-- The newest stored copy of each given content hash of one kind (resource or scope): one backward probe of
-- evidence_event_content_idx per hash. Every copy of a hash has the same payload.
SELECT c.hash::text AS hash, c.payload
FROM unnest(@hashes::text[]) AS h(hash)
CROSS JOIN LATERAL (
  SELECT e.content_hash AS hash, e.payload
  FROM evidence_event e
  WHERE e.tenant_id = @tenant_id AND e.project_id = @project_id AND e.environment_id = @environment_id
    AND e.kind = @kind::text AND e.kind <> 'span' AND e.content_hash = h.hash
  ORDER BY e.seq DESC
  LIMIT 1
) c;

-- name: ErasedTraces :many
-- The traces of the given ids that a pending end-user erasure keeps hidden.
SELECT DISTINCT trace_id::text AS trace_id
FROM end_user_erasure_trace
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND trace_id = ANY(@trace_ids::text[]);

-- name: EventsBySeq :many
-- The ledger events of the given seqs.
SELECT seq, kind, received_at, trace_id, redacted_at, payload
FROM evidence_event
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND seq = ANY(@seqs::bigint[]);

-- name: EventsAfter :many
-- The next ledger events after a seq, in seq order.
SELECT seq, kind, received_at, trace_id, redacted_at, payload
FROM evidence_event
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id AND seq > @after
ORDER BY seq
LIMIT @max_rows::bigint;

-- name: EventsByTraces :many
-- The span events of the given traces (a re-projection after an erasure is cancelled).
SELECT seq, kind, received_at, trace_id, redacted_at, payload
FROM evidence_event
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND kind = 'span' AND trace_id = ANY(@trace_ids::text[])
ORDER BY seq;

-- name: InsertCursor :exec
-- Creates the cursor of a chain when missing.
INSERT INTO span_rebuild_cursor (tenant_id, project_id, environment_id, last_seq, projection_tag)
VALUES (@tenant_id, @project_id, @environment_id, @last_seq, sqlc.narg('projection_tag'))
ON CONFLICT DO NOTHING;

-- name: AdvanceCursor :exec
-- One statement that always matches the cursor row, so it holds the row lock and reads the values under it. It moves
-- last_seq only from the old head (compare-and-set). A chain marked with another tag gets its tag dropped: the rows
-- this code projects may differ from that tag, so the rebuild lists the chain again.
UPDATE span_rebuild_cursor
SET last_seq = CASE WHEN last_seq = @previous_head THEN @head::bigint ELSE last_seq END,
    projection_tag = CASE WHEN projection_tag IS NOT NULL AND projection_tag <> @projection_tag::text THEN NULL
                          ELSE projection_tag END,
    updated_at = now()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id;

-- name: RebuildState :one
-- The cursor and the ledger head of a chain, in one statement.
SELECT h.seq AS head_seq, c.last_seq, c.projection_tag, c.rebuild_seq
FROM evidence_chain_head h
LEFT JOIN span_rebuild_cursor c
  ON c.tenant_id = h.tenant_id AND c.project_id = h.project_id AND c.environment_id = h.environment_id
WHERE h.tenant_id = @tenant_id AND h.project_id = @project_id AND h.environment_id = @environment_id;

-- name: LockCursor :one
-- The cursor row, locked until the transaction ends.
SELECT projection_tag, rebuild_seq
FROM span_rebuild_cursor
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
FOR UPDATE;

-- name: StartRebuildWalk :exec
UPDATE span_rebuild_cursor
SET rebuild_seq = 0, projection_tag = @projection_tag::text, updated_at = now()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id;

-- name: MarkProjected :exec
UPDATE span_rebuild_cursor
SET projection_tag = @projection_tag::text, rebuild_seq = NULL, updated_at = now()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id;

-- name: ReadCursor :one
SELECT last_seq, rebuild_seq, projection_tag
FROM span_rebuild_cursor
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id;

-- name: LockRebuildCursor :one
SELECT last_seq, rebuild_seq, projection_tag
FROM span_rebuild_cursor
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
FOR UPDATE;

-- name: LockChainHead :one
SELECT seq
FROM evidence_chain_head
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
FOR UPDATE;

-- name: MoveLastSeq :execrows
-- Compare-and-set of last_seq.
UPDATE span_rebuild_cursor
SET last_seq = @to_seq, updated_at = now()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND last_seq = @from_seq;

-- name: MoveRebuildSeq :execrows
-- Compare-and-set of rebuild_seq, for the walk of the same tag only; a null to_seq ends the walk.
UPDATE span_rebuild_cursor
SET rebuild_seq = sqlc.narg('to_seq'), updated_at = now()
WHERE tenant_id = @tenant_id AND project_id = @project_id AND environment_id = @environment_id
  AND rebuild_seq = @from_seq AND projection_tag = @projection_tag::text;

-- name: RebuildChains :many
-- The chains the rebuild covers (a SECURITY DEFINER function, outside any chain transaction).
SELECT tenant_id::text AS tenant_id, project_id::text AS project_id, environment_id::text AS environment_id
FROM ctxflow_span_rebuild_chains(@projection_tag::text, @all_chains::boolean, sqlc.narg('project_id'),
                                 sqlc.narg('environment_id'), @max_chains::integer);
