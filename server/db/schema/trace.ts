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
    /** What the span is: llm, tool, retrieval, rerank, turn_agent, turn_chain, app_http, app_db, app_mcp, other. */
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
/**
 * A retrieved or reranked document, or a record a span read: one row per element of the span's
 * list. Rows go with their span (cascade); a span projected again gets its rows replaced.
 */
export const spanDocument = pgTable(
  "span_document",
  {
    id: bigint("id", { mode: "number" })
      .primaryKey()
      .generatedAlwaysAsIdentity(),
    ...chainKey,
    spanId: bigint("span_id", { mode: "number" })
      .notNull()
      .references(() => span.id, { onDelete: "cascade" }),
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
