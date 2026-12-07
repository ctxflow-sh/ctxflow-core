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
import type { DeclaredC1 } from "../../semconv";
import { chainKey, environmentFk } from "./agent";

/**
 * The normalized span: one row per span, written in the transaction that appends it to the ledger
 * (`projectEvents`). It holds the facts the span says about itself in typed columns; the columns of
 * a span that was projected before they existed stay null until it is projected again. Lists inside
 * a span are child tables (`span_document`).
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
    startedAt: timestamp("started_at", { withTimezone: true }),
    endedAt: timestamp("ended_at", { withTimezone: true }),
    receivedAt: timestamp("received_at", { withTimezone: true }).notNull(),
    durationMs: doublePrecision("duration_ms"),
    status: text("status").notNull(),
    seq: bigint("seq", { mode: "number" }).notNull(),
    /** What the span is: llm, tool, retrieval, rerank, turn_agent, turn_chain, index_event, source_event, record_write, pipeline, step, app_http, app_db, app_mcp, other. */
    role: text("role"),
    /** Name of the adapter that decided the role. */
    dialect: text("dialect"),
    conversationKey: text("conversation_key"),
    conversationTitle: text("conversation_title"),
    endUserRef: text("end_user_ref"),
    agentKey: text("agent_key"),
    runtime: text("runtime"),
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
    // A step of a provenance graph (`ctxflow.step.*`, `ctxflow.pipeline.*`, the C1 keys of an `ingest.*`
    // span). The artifacts it names are in `span_artifact_ref`, the chunk ids in `span_chunk`.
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
    // An observer event (`index.change`, `source.version`, `ctxflow.observe.*`) or a record write
    // (`data.write`, `ctxflow.data.*`). Times are event time, kept as text (microseconds survive).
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
    uniqueIndex("span_identity_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.traceId,
      t.spanId,
    ),
    index("span_received_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.receivedAt,
      t.id,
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
  ],
);
/** Where the span rebuild stands in the ledger of a chain (the head `seq` it has projected). */
export const spanRebuildCursor = pgTable(
  "span_rebuild_cursor",
  {
    ...chainKey,
    lastSeq: bigint("last_seq", { mode: "number" }).notNull().default(0),
    attemptedAt: timestamp("attempted_at", { withTimezone: true }),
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
 * parallel lists; the document and chunks of an `ingest.*` span): one row per element, as the span
 * declares it (a failed step keeps what it declared). `position` is the place in the list of the
 * adapter, which leaves out an element with no id. Rows go with their span (cascade).
 */
export const spanArtifactRef = pgTable(
  "span_artifact_ref",
  {
    ...spanChild,
    /** `input` or `output`. */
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
    /** Bounded like `index_event.chunk_id`: the two join on it. */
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
