import {
  bigint,
  boolean,
  doublePrecision,
  index,
  integer,
  jsonb,
  pgTable,
  primaryKey,
  text,
  timestamp,
  uniqueIndex,
} from "drizzle-orm/pg-core";
import { sql } from "drizzle-orm";
import type { DeclaredC1 } from "../../semconv";
import type { JsonValue } from "../../ledger";
import { chainKey, confidence, environmentFk } from "./chain";

/**
 * The projected span: one row per span event of the ledger (per `seq`), written in the transaction
 * that appends it (`projectEvents`). A span that was received twice has two rows: a reader that
 * wants one row per span keeps the row with the highest `seq` of each span, inside its own query (a
 * `not exists` on a later `seq`, backed by `span_identity_idx`). The row holds the
 * facts the span says about itself in typed columns; the columns of a span that was projected before
 * they existed stay null until it is projected again. A span can play several parts at once: each
 * part has a kind column (`turn_kind`, `llm_operation`, `tool_kind`, `app_protocol`, `step_kind`,
 * `obs_kind`) that is null when the span does not play it. Lists inside a span are child tables
 * (`span_document`, `span_artifact_ref`, `span_artifact_pair`, `span_chunk`, `span_link`, `span_event`).
 * Times from the OTLP nanoseconds are kept with microseconds, as text.
 */
export const span = pgTable(
  "span",
  {
    id: bigint("id", { mode: "number" })
      .primaryKey()
      .generatedAlwaysAsIdentity(),
    ...chainKey,
    traceId: text("trace_id").notNull(),
    spanId: text("span_id").notNull(),
    traceRef: text("trace_ref").notNull(),
    spanRef: text("span_ref").notNull(),
    parentSpanId: text("parent_span_id"),
    name: text("name").notNull(),
    kind: text("kind").notNull(),
    serviceName: text("service_name"),
    scopeName: text("scope_name"),
    scopeVersion: text("scope_version"),
    startedAt: timestamp("started_at", { withTimezone: true, mode: "string" }),
    endedAt: timestamp("ended_at", { withTimezone: true, mode: "string" }),
    receivedAt: timestamp("received_at", { withTimezone: true }).notNull(),
    durationMs: doublePrecision("duration_ms"),
    status: text("status").notNull(),
    seq: bigint("seq", { mode: "number" }).notNull(),
    conversationKey: text("conversation_key"),
    // `stableRef(environment_id, conversation_key)`, written at projection (`conversationRefOf`).
    conversationRef: text("conversation_ref"),
    conversationTitle: text("conversation_title"),
    endUserRef: text("end_user_ref"),
    agentKey: text("agent_key"),
    /** `gen_ai.agent.name`. */
    agentName: text("agent_name"),
    runtime: text("runtime"),
    /** `agent` or `chain`: the span is a turn candidate (null when it is not one). */
    turnKind: text("turn_kind"),
    turnStatus: text("turn_status"),
    turnConfidence: confidence("turn_confidence"),
    /** Adapter of the best turn draft (the one `turn.adapter` would carry). */
    turnAdapter: text("turn_adapter"),
    /** What the model call is, as the adapter drafted it (`chat`, `text_completion`, `generate_content`, `llm`); null when the span is not one. */
    llmOperation: text("llm_operation"),
    llmConfidence: confidence("llm_confidence"),
    /** `model` for a GenAI inference or embeddings span, `mcp` for the client side of an MCP call, `other` for any other span a dialect adapter reads (null: none does). */
    transportDialect: text("transport_dialect"),
    llmProvider: text("llm_provider"),
    llmModel: text("llm_model"),
    // Token counts as the span reports them: no arithmetic between them.
    llmTokensIn: bigint("llm_tokens_in", { mode: "number" }),
    llmTokensOut: bigint("llm_tokens_out", { mode: "number" }),
    llmTokensCacheRead: bigint("llm_tokens_cache_read", { mode: "number" }),
    llmTokensCacheWrite: bigint("llm_tokens_cache_write", { mode: "number" }),
    llmTokensReasoning: bigint("llm_tokens_reasoning", { mode: "number" }),
    toolName: text("tool_name"),
    toolKind: text("tool_kind"),
    toolSide: text("tool_side"),
    toolCallId: text("tool_call_id"),
    toolRemote: boolean("tool_remote"),
    toolServer: text("tool_server"),
    toolDeclaredOp: text("tool_declared_op"),
    toolStatus: text("tool_status"),
    toolConfidence: confidence("tool_confidence"),
    /** Adapter of the best tool draft. */
    toolAdapter: text("tool_adapter"),
    /** The side is a default (the span says nothing): `dedup` takes it from the enclosing tool call. */
    toolSideInferred: boolean("tool_side_inferred"),
    /** `tool.pairId ?? operation.pairId`: the model's call id, else the MCP `mcp.session.id:jsonrpc.request.id`. */
    pairId: text("pair_id"),
    // An HTTP, database or MCP call, made (client span) or served (server span). Never content:
    // no query text, no URL query, no header (see `requestOf` and the client call adapter).
    appProtocol: text("app_protocol"),
    appOperation: text("app_operation"),
    appHost: text("app_host"),
    appPort: integer("app_port"),
    appTarget: text("app_target"),
    appTargetTemplate: text("app_target_template"),
    appSystem: text("app_system"),
    appStatusCode: integer("app_status_code"),
    appAccess: text("app_access"),
    appScheme: text("app_scheme"),
    /** `client` or `server`. */
    appSide: text("app_side"),
    appTemplateDerived: boolean("app_template_derived"),
    appServer: text("app_server"),
    appDeclaredOp: text("app_declared_op"),
    appAccessBasis: text("app_access_basis"),
    /** An MCP protocol method (grouped in the UI). */
    appProtocolCall: boolean("app_protocol_call"),
    appGraphqlType: text("app_graphql_type"),
    appStatus: text("app_status"),
    /** Adapter of the operation. */
    appAdapter: text("app_adapter"),
    // A step of a provenance graph (`ctxflow.step.*`, `ctxflow.pipeline.*`, the C1 keys of an `ingest.*`
    // span). The artifacts it names are in `span_artifact_ref`, the chunk ids in `span_chunk`.
    /** `parse`, `chunk`, `embed`, `upsert`, `delete`, `data-write`, `run`, `document` or `generic`; null when the span is not a step. */
    stepKind: text("step_kind"),
    stepName: text("step_name"),
    stepAttempt: integer("step_attempt"),
    /** How the outputs derive from the inputs: `all`, `pairs` or `explicit`. */
    stepDerivation: text("step_derivation"),
    /** `ok` or `failed`. */
    stepStatus: text("step_status"),
    pipelineRef: text("pipeline_ref"),
    pipelineName: text("pipeline_name"),
    pipelineParentRef: text("pipeline_parent_ref"),
    /** `ctxflow.source_version` and `ctxflow.source_hash` of the span, as the step keeps them. */
    stepVersionLabel: text("step_version_label"),
    stepVersionHash: text("step_version_hash"),
    // The other keys a step declares (`StepDraft.declared`). The source id is bounded.
    stepSourceId: text("step_source_id"),
    stepIdMode: text("step_id_mode"),
    stepChunkerVersion: text("step_chunker_version"),
    stepEmbedModel: text("step_embed_model"),
    stepTruncated: boolean("step_truncated"),
    stepIgnored: text("step_ignored").array(),
    // An observer event (`index.change`, `source.version`, `ctxflow.observe.*`) or a record write
    // (`data.write`, `ctxflow.data.*`). Times are event time, kept as text (microseconds survive).
    /** `index_event`, `source_event` or `record_write` (the kind of the event); null when the span reports none. */
    obsKind: text("obs_kind"),
    obsOp: text("obs_op"),
    obsLevel: text("obs_level"),
    obsEventId: text("obs_event_id"),
    obsObservedAt: timestamp("obs_observed_at", {
      withTimezone: true,
      mode: "string",
    }),
    obsSince: timestamp("obs_since", { withTimezone: true, mode: "string" }),
    obsPollIntervalS: doublePrecision("obs_poll_interval_s"),
    obsConfigVersion: text("obs_config_version"),
    obsResync: boolean("obs_resync"),
    obsVersion: text("obs_version"),
    obsIndexName: text("obs_index_name"),
    obsChunkId: text("obs_chunk_id"),
    obsTextHash: text("obs_text_hash"),
    obsSourceName: text("obs_source_name"),
    obsSourceId: text("obs_source_id"),
    obsSourceVersion: text("obs_source_version"),
    obsSourceHash: text("obs_source_hash"),
    /** What the source id names: `document` or `record`. */
    obsSourceKind: text("obs_source_kind"),
    obsEtag: text("obs_etag"),
    obsLastModified: timestamp("obs_last_modified", {
      withTimezone: true,
      mode: "string",
    }),
    obsSize: bigint("obs_size", { mode: "number" }),
    obsIdMode: text("obs_id_mode"),
    obsChunkerVersion: text("obs_chunker_version"),
    obsEmbedModel: text("obs_embed_model"),
    obsDataSource: text("obs_data_source"),
  },
  (t) => [
    environmentFk("span_environment_fk", t).onDelete("cascade"),
    // One row per span event of the ledger.
    uniqueIndex("span_seq_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.seq,
    ),
    // The versions of one span, the latest first (the per-query latest-version anti-join).
    index("span_identity_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.traceId,
      t.spanId,
      t.seq.desc(),
    ),
    index("span_received_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.receivedAt,
      t.id,
    ),
    // `newest` of the span list: the latest receipt first, as `order by received_at desc nulls last, span_ref`.
    index("span_received_desc_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.receivedAt.desc(),
      t.spanRef,
    ),
    index("span_trace_ref_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.traceRef,
    ),
    index("span_service_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.serviceName,
      t.receivedAt,
    ),
    index("span_status_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.status,
      t.receivedAt,
    ),
    // Partial indexes for the read-time labelling of marks. Drizzle cannot declare INCLUDE: the
    // columns each index covers are added in migration 0088 and are listed in the comment above it.
    // Activity spans of a window (turn, LLM or tool); covers trace_id, span_id, parent_span_id,
    // started_at, turn_kind, tool_kind, llm_operation.
    index("span_activity_received_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.receivedAt)
      .where(
        sql`${t.turnKind} = 'agent' or ${t.llmOperation} is not null or ${t.toolName} is not null or ${t.toolKind} is not null`,
      ),
    // The traces of one conversation; covers trace_id and ended_at (migration 0090).
    index("span_conversation_idx")
      .on(
        t.tenantId,
        t.projectId,
        t.environmentId,
        t.conversationKey,
        t.startedAt,
      )
      .where(sql`${t.conversationKey} is not null`),
    // Resolves a conversation ref (a hash, not invertible) to its key with one probe (migration 0091).
    index("span_conversation_ref_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.conversationRef)
      .where(sql`${t.conversationRef} is not null`),
    // The carriers of one pipeline run; covers trace_id, span_id, seq, step_name, status, ended_at.
    index("span_pipeline_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.pipelineRef, t.startedAt)
      .where(sql`${t.pipelineRef} is not null`),
    // The pipeline runs of a window; covers pipeline_ref, started_at.
    index("span_pipeline_received_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.receivedAt)
      .where(sql`${t.pipelineRef} is not null`),
    // The child runs of a run.
    index("span_pipeline_parent_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.pipelineParentRef)
      .where(sql`${t.pipelineParentRef} is not null`),
    // The spans of one end user in a window (the user filter of the reads).
    index("span_end_user_received_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.endUserRef, t.receivedAt)
      .where(sql`${t.endUserRef} is not null`),
    // Pipeline and lineage spans of a window by kind (parse, delete, upsert, data-write, generic …).
    index("span_step_kind_received_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.stepKind, t.receivedAt)
      .where(sql`${t.stepKind} is not null`),
    // Tool spans of a window (the narrowing of the actions reads); covers tool_name, trace_id (migration 0098).
    index("span_tool_received_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.receivedAt)
      .where(sql`${t.toolKind} is not null`),
    // Operation spans of a window (app calls, record writes); covers id, trace_id, span_id, seq, app_protocol
    // (migration 0098).
    index("span_operation_received_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.receivedAt)
      .where(
        sql`${t.appProtocol} is not null or ${t.obsKind} = 'record_write'`,
      ),
  ],
);
/**
 * Where the span projection of a chain stands against its ledger. One row per chain.
 *
 * - `last_seq`: every ledger event up to it has a `span` row. The append hook moves it to the new
 *   head when it was at the old head (`last_seq = previous head`); a chain that is behind its head
 *   (no row, or `last_seq < head`) is caught up by `pnpm span:rebuild`, which walks `last_seq`
 *   forward. Reads are `ready` exactly when `last_seq >= head`.
 * - `projection_tag`: `PROJECTION_TAG` (`server/trace/projection-tag.ts`) of the code the rows are written with. A new
 *   chain gets the tag of the code that appends to it, and a re-projection sets it when it starts (to
 *   the tag it writes with). When it differs from the running code (or is
 *   null) the chain needs a full re-projection. The append hook guards this: an append by code whose
 *   tag differs from the stored one (for example a server of another version during a rolling
 *   upgrade) sets it to null, so the chain is listed again and re-projected. An append with the
 *   same tag does not write it.
 * - `rebuild_seq`: the cursor of that re-projection (a version bump, or `--all`), separate from
 *   `last_seq`. Null: no re-projection is running. Not null: the events up to it were written again
 *   with the code of `projection_tag`, and the walk goes on after it. The walk never changes
 *   `last_seq`, so reads stay `ready` and the old rows are served until a batch writes them again.
 *   It ends when no ledger event is left after `rebuild_seq`, which is cleared then. An event
 *   appended meanwhile is projected by the hook, and the walk reaches it again (same content).
 */
export const spanRebuildCursor = pgTable(
  "span_rebuild_cursor",
  {
    ...chainKey,
    lastSeq: bigint("last_seq", { mode: "number" }).notNull().default(0),
    projectionTag: text("projection_tag"),
    rebuildSeq: bigint("rebuild_seq", { mode: "number" }),
    updatedAt: timestamp("updated_at", { withTimezone: true })
      .notNull()
      .defaultNow(),
  },
  (t) => [
    primaryKey({ columns: [t.tenantId, t.projectId, t.environmentId] }),
    environmentFk("span_rebuild_cursor_environment_fk", t).onDelete("cascade"),
  ],
);
/** Columns every child table of `span` has: its own id, the chain and the span (rows go with it). */
const spanChild = {
  id: bigint("id", { mode: "number" }).primaryKey().generatedAlwaysAsIdentity(),
  ...chainKey,
  spanId: bigint("span_id", { mode: "number" })
    .notNull()
    .references(() => span.id, { onDelete: "cascade" }),
};
/**
 * A retrieved or reranked document, or a record a span read: one row per element of the span's
 * list. Rows go with their span (cascade); a span projected again gets its rows replaced.
 */
export const spanDocument = pgTable(
  "span_document",
  {
    ...spanChild,
    rank: integer("rank").notNull(),
    /** Chunk id or record key as declared (else made from the text hash or the position). */
    itemRef: text("item_ref").notNull(),
    score: doublePrecision("score"),
    /** `chunk`, `record` or `resource`. */
    kind: text("kind").notNull(),
    contentHash: text("content_hash"),
    textHash: text("text_hash"),
    /** What the span declared about the item (C1 keys), as received. */
    declared: jsonb("declared").$type<DeclaredC1>(),
    verifiable: boolean("verifiable").notNull().default(true),
    identified: boolean("identified").notNull().default(true),
  },
  (t) => [
    environmentFk("span_document_environment_fk", t).onDelete("cascade"),
    uniqueIndex("span_document_rank_uq").on(t.spanId, t.rank),
    index("span_document_item_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.itemRef,
    ),
  ],
);

/**
 * An artifact a step span names as input or output (`ctxflow.step.input_ids`, `output_ids` and their
 * parallel lists; the document and chunks of an `ingest.*` span), or the document an `ingest.upsert`
 * names by its C1 keys (`direction = 'document'`, position 0): one row per element, as the span
 * declares it (a failed step keeps what it declared). `position` is the place in the list the span
 * declared, so an element with no id leaves a gap: the positions of `span_artifact_pair` are the
 * same. Rows go with their span (cascade).
 */
export const spanArtifactRef = pgTable(
  "span_artifact_ref",
  {
    ...spanChild,
    /** `input`, `output` or `document`. */
    direction: text("direction").notNull(),
    position: integer("position").notNull(),
    /** `document`, `chunk`, `record`, a kind a client declared, or `''` for a plain value. */
    artifactKind: text("artifact_kind").notNull(),
    artifactRef: text("artifact_ref").notNull(),
    versionLabel: text("version_label"),
    versionHash: text("version_hash"),
  },
  (t) => [
    environmentFk("span_artifact_ref_environment_fk", t).onDelete("cascade"),
    uniqueIndex("span_artifact_ref_position_uq").on(
      t.spanId,
      t.direction,
      t.position,
    ),
    index("span_artifact_ref_artifact_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.artifactKind,
      t.artifactRef,
    ),
  ],
);
/**
 * A chunk id an `ingest.chunk`, `ingest.upsert` or `ingest.delete` span declares
 * (`ctxflow.chunks.ids` and `text_hashes`): one row per id, `position` is its place in the span's
 * list (the same place in the text hashes). Rows go with their span (cascade).
 */
export const spanChunk = pgTable(
  "span_chunk",
  {
    ...spanChild,
    position: integer("position").notNull(),
    /** Bounded, like the chunk ids of the other span tables. */
    chunkId: text("chunk_id").notNull(),
    textHash: text("text_hash"),
  },
  (t) => [
    environmentFk("span_chunk_environment_fk", t).onDelete("cascade"),
    uniqueIndex("span_chunk_position_uq").on(t.spanId, t.position),
    index("span_chunk_chunk_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.chunkId,
    ),
  ],
);

/**
 * A pair of an explicit derivation (`ctxflow.step.output_derived_from`): the output at
 * `output_position` derives from the input at `input_position`, the positions of `span_artifact_ref`
 * (`direction` `output` and `input`). Only pairs whose two ends are named. Rows go with their span.
 */
export const spanArtifactPair = pgTable(
  "span_artifact_pair",
  {
    ...spanChild,
    inputPosition: integer("input_position").notNull(),
    outputPosition: integer("output_position").notNull(),
  },
  (t) => [
    environmentFk("span_artifact_pair_environment_fk", t).onDelete("cascade"),
    uniqueIndex("span_artifact_pair_uq").on(
      t.spanId,
      t.inputPosition,
      t.outputPosition,
    ),
  ],
);

/**
 * A link of the span (OTLP `links`, as the ledger keeps them: content attributes are already off):
 * one row per link, `position` is its place in the span's list. Rows go with their span (cascade).
 */
export const spanLink = pgTable(
  "span_link",
  {
    ...spanChild,
    position: integer("position").notNull(),
    linkedTraceId: text("linked_trace_id").notNull(),
    linkedSpanId: text("linked_span_id").notNull(),
    traceState: text("trace_state"),
    attributes: jsonb("attributes").$type<JsonValue>(),
  },
  (t) => [
    environmentFk("span_link_environment_fk", t).onDelete("cascade"),
    uniqueIndex("span_link_position_uq").on(t.spanId, t.position),
    index("span_link_linked_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.linkedTraceId,
    ),
  ],
);

/**
 * An event of the span (OTLP `events`, as the ledger keeps them: the content attributes, such as
 * `exception.message`, `exception.stacktrace` and the GenAI prompts, never reach the ledger, so they
 * are not here): one row per event, `position` is its place in the span's list. The time keeps
 * microseconds. Rows go with their span (cascade).
 */
export const spanEvent = pgTable(
  "span_event",
  {
    ...spanChild,
    position: integer("position").notNull(),
    name: text("name").notNull(),
    time: timestamp("time", { withTimezone: true, mode: "string" }),
    exceptionType: text("exception_type"),
    /** Always null today: the ingest content gate removes `exception.message`; the text lives in `span_text` under the content policy. */
    exceptionMessage: text("exception_message"),
    attributes: jsonb("attributes").$type<JsonValue>(),
  },
  (t) => [
    environmentFk("span_event_environment_fk", t).onDelete("cascade"),
    uniqueIndex("span_event_position_uq").on(t.spanId, t.position),
  ],
);
