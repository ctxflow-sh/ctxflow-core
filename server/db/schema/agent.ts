import { sql } from "drizzle-orm";
import {
  bigint,
  boolean,
  check,
  doublePrecision,
  foreignKey,
  index,
  integer,
  jsonb,
  pgEnum,
  pgTable,
  primaryKey,
  text,
  timestamp,
  uniqueIndex,
  unique,
  type AnyPgColumn,
} from "drizzle-orm/pg-core";
import { DERIVED_SIGNALS, SIGNALS } from "../../../shared/capabilities";
import {
  ACCESS_BASIS_VALUES,
  ACCESS_VALUES,
  DECLARED_OPERATION_VALUES,
} from "../../../shared/operation-access";
import type { DeclaredC1 } from "../../semconv";
import { environment } from "./tenancy";

/**
 * Canonical agent model (M06 T1, core-architecture §4.2): what the normalizer derives from the
 * evidence ledger (P6: derived data is recomputed, never the source of truth). Every row carries
 * the chain key (`tenant_id`, `project_id`, `environment_id`), `created_at` and the provenance
 * of the derivation (`confidence`, `method`, `adapter`, `adapter_version`, `evidence_ids`).
 *
 * `evidence_ids` holds `evidence_event.seq` values of the row's chain, not the identity `id`:
 * `seq` is unique and stable inside the chain (the tenant/project/environment of the row), and
 * stays valid if the ledger moves to another store (ADR-007). Natural unique keys make every
 * write an idempotent upsert. RLS (tenant AND project, FORCE, read/write for the app role) lives
 * in migration 0008_agent_rls.sql, NOT here. Derived rows may be updated and deleted.
 */

/** Core-architecture §4.3. */
export const confidence = pgEnum("confidence", [
  "verified",
  "declared",
  "observed",
  "unresolved",
]);

/** Aggregate entities that `evidence_link` can point at. */
export const entityKind = pgEnum("entity_kind", [
  "agent",
  "principal",
  "conversation",
  "environment_signal",
]);

/** Capability signals of core-architecture §2.5 (the list lives in `shared/capabilities.ts`). */
export const signalKind = pgEnum("signal_kind", SIGNALS);

/** Chain key columns shared by every table. */
export const chainKey = {
  tenantId: text("tenant_id").notNull(),
  projectId: text("project_id").notNull(),
  environmentId: text("environment_id").notNull(),
};

interface ChainKeyColumns {
  tenantId: AnyPgColumn;
  projectId: AnyPgColumn;
  environmentId: AnyPgColumn;
}

/** Composite FK to `environment`, so a row cannot point at another tenant's environment. */
export function environmentFk(name: string, table: ChainKeyColumns) {
  return foreignKey({
    columns: [table.tenantId, table.projectId, table.environmentId],
    foreignColumns: [
      environment.tenantId,
      environment.projectId,
      environment.id,
    ],
    name,
  });
}

/** Chain key columns plus the id of a table that is the target of composite foreign keys. */
interface ChainParent extends ChainKeyColumns {
  id: AnyPgColumn;
}

/**
 * Composite FK `(tenant_id, project_id, environment_id, <id>)` to a parent row, so a child cannot
 * point at a row of another chain. The parent needs the matching `*_chain_id_uq` constraint. No
 * `SET NULL` action: it would null the chain key columns; the normalizer clears references itself.
 */
export function parentFk(
  name: string,
  table: ChainKeyColumns,
  column: AnyPgColumn,
  parent: ChainParent,
) {
  return foreignKey({
    columns: [table.tenantId, table.projectId, table.environmentId, column],
    foreignColumns: [
      parent.tenantId,
      parent.projectId,
      parent.environmentId,
      parent.id,
    ],
    name,
  });
}

/** Unique `(tenant_id, project_id, environment_id, id)`: the target of the composite FKs. */
export function chainIdUnique(name: string, t: ChainParent) {
  return unique(name).on(t.tenantId, t.projectId, t.environmentId, t.id);
}

/** Provenance columns of every derived row (no evidence list: see `perTraceEvidence`). */
export const derived = {
  createdAt: timestamp("created_at", { withTimezone: true })
    .defaultNow()
    .notNull(),
  confidence: confidence("confidence").notNull(),
  /** How the value was obtained, e.g. `declared` (attribute), `joined` (same trace). */
  method: text("method").notNull(),
  adapter: text("adapter").notNull(),
  adapterVersion: text("adapter_version").notNull(),
};

/**
 * Per-trace rows (turn, tool_call, context_item) are rebuilt from all the spans of their trace:
 * `evidence_ids` holds the `evidence_event.seq` values (same chain) that justify the row, sorted
 * and without repeats. The size is bounded by the spans of one trace.
 */
export const perTraceEvidence = {
  evidenceIds: bigint("evidence_ids", { mode: "number" })
    .array()
    .notNull()
    .default(sql`'{}'::bigint[]`),
};

/**
 * Evidence summary of the aggregate rows (agent, principal, conversation, environment_signal),
 * which are seen by every span that mentions them and so cannot hold a list: the first and last
 * `seq` and how many distinct spans mentioned the row. Each batch adds only the spans that are
 * new in it, so the values do not depend on how the ledger was split into batches. The full list
 * is in `evidence_link`.
 */
const aggregateEvidence = {
  firstSeq: bigint("first_seq", { mode: "number" }).notNull(),
  lastSeq: bigint("last_seq", { mode: "number" }).notNull(),
  evidenceCount: bigint("evidence_count", { mode: "number" }).notNull(),
};

const id = () =>
  bigint("id", { mode: "number" }).primaryKey().generatedAlwaysAsIdentity();

/** An agent (a `service.name`) seen in the environment. */
export const agent = pgTable(
  "agent",
  {
    id: id(),
    ...chainKey,
    serviceName: text("service_name").notNull(),
    name: text("name"),
    /** codex, n8n, langgraph... */
    runtime: text("runtime"),
    ...derived,
    ...aggregateEvidence,
  },
  (t) => [
    environmentFk("agent_environment_fk", t),
    chainIdUnique("agent_chain_id_uq", t),
    uniqueIndex("agent_key_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.serviceName,
    ),
  ],
);

/** A user as received (`user.id`); pseudonymization is decided in ADR-010 (M18). */
export const principal = pgTable(
  "principal",
  {
    id: id(),
    ...chainKey,
    userRef: text("user_ref").notNull(),
    /** `human` or `service`. */
    kind: text("kind").notNull().default("human"),
    ...derived,
    ...aggregateEvidence,
  },
  (t) => [
    environmentFk("principal_environment_fk", t),
    chainIdUnique("principal_chain_id_uq", t),
    uniqueIndex("principal_key_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.userRef,
    ),
  ],
);

/** A conversation (`gen_ai.conversation.id` / `session.id`). */
export const conversation = pgTable(
  "conversation",
  {
    id: id(),
    ...chainKey,
    /** The conversation id as emitted by the instrumentation. */
    conversationKey: text("conversation_key").notNull(),
    /**
     * Opaque id for URLs, stable across a replay (ids are not): `stableRef(environment_id,
     * conversation_key)`, see `server/utils/ref.ts`. Migration 0051 fills it with the same formula.
     */
    ref: text("ref").notNull(),
    agentId: bigint("agent_id", { mode: "number" }),
    principalId: bigint("principal_id", { mode: "number" }),
    /** The title the application declared (`ctxflow.conversation.title`); null when none. Shown as is. */
    title: text("title"),
    firstSeen: timestamp("first_seen", { withTimezone: true }).notNull(),
    lastSeen: timestamp("last_seen", { withTimezone: true }).notNull(),
    ...derived,
    ...aggregateEvidence,
  },
  (t) => [
    environmentFk("conversation_environment_fk", t),
    chainIdUnique("conversation_chain_id_uq", t),
    parentFk("conversation_agent_fk", t, t.agentId, agent),
    parentFk("conversation_principal_fk", t, t.principalId, principal),
    uniqueIndex("conversation_key_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.conversationKey,
    ),
    uniqueIndex("conversation_ref_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.ref,
    ),
    // Serves the read API list: newest first within an environment.
    index("conversation_first_seen_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.firstSeen.desc(),
      t.id.desc(),
    ),
    // Serve the list filters (user, agent): same order, one more equality before the time.
    index("conversation_principal_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.principalId,
      t.firstSeen.desc(),
      t.id.desc(),
    ),
    index("conversation_agent_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.agentId,
      t.firstSeen.desc(),
      t.id.desc(),
    ),
  ],
);

/** A turn: one trace with a root agent span. */
export const turn = pgTable(
  "turn",
  {
    id: id(),
    ...chainKey,
    conversationId: bigint("conversation_id", { mode: "number" }),
    agentId: bigint("agent_id", { mode: "number" }),
    /** User the trace names (`user.id`); with the conversation it is what S2 counts. */
    principalId: bigint("principal_id", { mode: "number" }),
    /** Order inside the conversation (by start time); null without a conversation. */
    seq: integer("seq"),
    traceId: text("trace_id").notNull(),
    rootSpanId: text("root_span_id").notNull(),
    /** Opaque id for URLs, stable across a replay: `<trace_id>-<root_span_id>` (the natural key). */
    ref: text("ref").notNull(),
    startedAt: timestamp("started_at", { withTimezone: true }),
    endedAt: timestamp("ended_at", { withTimezone: true }),
    tokensIn: bigint("tokens_in", { mode: "number" }),
    tokensOut: bigint("tokens_out", { mode: "number" }),
    /** Model of the turn span, else of its first LLM call. */
    model: text("model"),
    /** `ok`, `error` or `unset`. */
    status: text("status"),
    /** Watermark: no more spans of the trace are expected. */
    closed: boolean("closed").notNull().default(false),
    /** Span of the step this turn runs in (7-2b), null outside any step. Joins `step (trace_ref, span_ref)`; no FK. */
    stepSpanRef: text("step_span_ref"),
    ...derived,
    ...perTraceEvidence,
  },
  (t) => [
    environmentFk("turn_environment_fk", t),
    chainIdUnique("turn_chain_id_uq", t),
    parentFk("turn_conversation_fk", t, t.conversationId, conversation),
    parentFk("turn_agent_fk", t, t.agentId, agent),
    parentFk("turn_principal_fk", t, t.principalId, principal),
    uniqueIndex("turn_key_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.traceId,
      t.rootSpanId,
    ),
    uniqueIndex("turn_ref_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.ref,
    ),
    index("turn_conversation_idx").on(t.conversationId, t.seq),
    index("turn_principal_idx").on(t.principalId),
    // Serves the metric views: slices of an environment by event time (`occurred_at`).
    index("turn_occurred_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      sql`coalesce(${t.startedAt}, ${t.endedAt}, ${t.createdAt})`,
    ),
  ],
);

/** A tool call made during a turn. */
export const toolCall = pgTable(
  "tool_call",
  {
    id: id(),
    ...chainKey,
    turnId: bigint("turn_id", { mode: "number" }).notNull(),
    toolName: text("tool_name").notNull(),
    /** `client` or `server`. */
    side: text("side").notNull(),
    /** `tool`, `retrieval` or `rerank`. */
    kind: text("kind"),
    /** Span id of the call. */
    spanRef: text("span_ref").notNull(),
    status: text("status"),
    /** Start of the call's span; orders the steps of a turn (null in rows written before it). */
    startedAt: timestamp("started_at", { withTimezone: true }),
    /** End of the call's span; with `started_at` it gives the duration (null in rows written before it). */
    endedAt: timestamp("ended_at", { withTimezone: true }),
    /** Pairing of the client and server side of the same call. */
    pairId: text("pair_id"),
    /** The call crosses a process boundary (span kind CLIENT, MCP or RPC): it needs a server twin. */
    remote: boolean("remote").notNull().default(false),
    /** MCP server the call went to (6-2, D19); null for a tool that is not an MCP call. */
    serverName: text("server_name"),
    /** `read`, `write` or `unknown`: `write` if any child call or `data.write` writes (6-2, D17). */
    access: text("access", { enum: ACCESS_VALUES }),
    /** What the tool span declared with `ctxflow.data.operation`, as received (6-2, D13). */
    declaredOperation: text("declared_operation", {
      enum: DECLARED_OPERATION_VALUES,
    }),
    ...derived,
    ...perTraceEvidence,
  },
  (t) => [
    environmentFk("tool_call_environment_fk", t),
    check(
      "tool_call_access_ck",
      sql`${t.access} in ('read', 'write', 'unknown')`,
    ),
    check(
      "tool_call_declared_operation_ck",
      sql`${t.declaredOperation} in ('read', 'write', 'update', 'delete')`,
    ),
    chainIdUnique("tool_call_chain_id_uq", t),
    parentFk("tool_call_turn_fk", t, t.turnId, turn).onDelete("cascade"),
    uniqueIndex("tool_call_key_uq").on(t.turnId, t.spanRef),
  ],
);

/**
 * An HTTP, database or MCP call (6-2). In a turn when `turn_id` is set (under its tool when
 * `tool_call_id` is set), otherwise it is app traffic ("App calls"). Per-trace row: rebuilt by
 * `trace_ref`. Holds no content (no query text, no URL query, no arguments).
 */
export const callOperation = pgTable(
  "call_operation",
  {
    id: id(),
    ...chainKey,
    traceRef: text("trace_ref").notNull(),
    spanRef: text("span_ref").notNull(),
    /** Span of the step the call ran in (7-2b), null outside any step. Joins `step (trace_ref, span_ref)`; no FK. */
    stepSpanRef: text("step_span_ref"),
    turnId: bigint("turn_id", { mode: "number" }),
    toolCallId: bigint("tool_call_id", { mode: "number" }),
    /** Span id of the call this operation is the transport of: the model call (R2) or the MCP call (`mcp_transport`). */
    llmCallRef: text("llm_call_ref"),
    serviceName: text("service_name"),
    /** `http`, `db` or `mcp`. */
    protocol: text("protocol", { enum: ["http", "db", "mcp"] }).notNull(),
    /** `client` or `server`. */
    side: text("side", { enum: ["client", "server"] }).notNull(),
    /** Pairing of the client and server side of the same MCP call (R3). */
    pairId: text("pair_id"),
    /**
     * HTTP method, database operation or MCP method (`method` is taken by the derivation
     * provenance of `derived`).
     */
    operation: text("operation"),
    scheme: text("scheme"),
    host: text("host"),
    port: integer("port"),
    /** Real path, table or MCP resource, without query or fragment. */
    target: text("target"),
    /** Grouping key of `target`: `url.template`, or the derived one (D16). */
    targetTemplate: text("target_template"),
    templateDerived: boolean("template_derived").notNull().default(false),
    /** Database system (`db.system.name`). */
    system: text("system"),
    /** MCP server (D19). */
    serverName: text("server_name"),
    statusCode: integer("status_code"),
    /** `ok` or `error`. */
    status: text("status", { enum: ["ok", "error"] }),
    declaredOperation: text("declared_operation", {
      enum: DECLARED_OPERATION_VALUES,
    }),
    access: text("access", { enum: ACCESS_VALUES }).notNull(),
    /** What decided `access`: the declared operation, the GraphQL type, the method (UI: "by method") or nothing. */
    accessBasis: text("access_basis", { enum: ACCESS_BASIS_VALUES })
      .notNull()
      .default("none"),
    /** MCP protocol method, grouped in the UI (D12). */
    protocolCall: boolean("protocol_call").notNull().default(false),
    /** HTTP transport of a model call (R2): folded under it, not counted as a tool write. */
    modelTransport: boolean("model_transport").notNull().default(false),
    /** JSON-RPC transport of an MCP call (an HTTP CLIENT call under the client side of one): folded under it, not counted. */
    mcpTransport: boolean("mcp_transport").notNull().default(false),
    startedAt: timestamp("started_at", { withTimezone: true }).notNull(),
    endedAt: timestamp("ended_at", { withTimezone: true }),
    ...derived,
    ...perTraceEvidence,
  },
  (t) => [
    environmentFk("call_operation_environment_fk", t),
    parentFk("call_operation_turn_fk", t, t.turnId, turn).onDelete("cascade"),
    parentFk("call_operation_tool_call_fk", t, t.toolCallId, toolCall).onDelete(
      "cascade",
    ),
    check(
      "call_operation_protocol_ck",
      sql`${t.protocol} in ('http', 'db', 'mcp')`,
    ),
    check("call_operation_side_ck", sql`${t.side} in ('client', 'server')`),
    check(
      "call_operation_declared_operation_ck",
      sql`${t.declaredOperation} in ('read', 'write', 'update', 'delete')`,
    ),
    check(
      "call_operation_access_ck",
      sql`${t.access} in ('read', 'write', 'unknown')`,
    ),
    check(
      "call_operation_access_basis_ck",
      sql`${t.accessBasis} in ('declared', 'graphql', 'method', 'none')`,
    ),
    uniqueIndex("call_operation_key_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.traceRef,
      t.spanRef,
    ),
    index("call_operation_started_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.startedAt.desc(),
    ),
    index("call_operation_turn_idx").on(t.turnId),
    index("call_operation_tool_call_idx").on(t.toolCallId),
    // Serves the App calls aggregation (R4).
    index("call_operation_agg_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.serviceName,
      t.protocol,
      t.host,
      t.targetTemplate,
      t.startedAt,
    ),
    // App traffic is the rows with no turn and no step: a window scan reads those only, not every call of the turns and steps.
    index("call_operation_app_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.startedAt)
      .where(sql`${t.turnId} is null and ${t.stepSpanRef} is null`),
  ],
);

/** A document, chunk or record that a tool call returned. Resolution against the index is M12. */
export const contextItem = pgTable(
  "context_item",
  {
    id: id(),
    ...chainKey,
    toolCallId: bigint("tool_call_id", { mode: "number" }).notNull(),
    rank: integer("rank").notNull(),
    /** `chunk`, `record` or `resource`. */
    kind: text("kind").notNull(),
    /** chunk_id or record_key as declared. */
    itemRef: text("item_ref").notNull(),
    score: doublePrecision("score"),
    /** What the span declared about the item (C1), as received. */
    declaredC1: jsonb("declared_c1").$type<DeclaredC1>(),
    /** Hash of the content made at the edge (S6). */
    contentHash: text("content_hash"),
    /**
     * Plain sha256 text hash of the item as the vector store returned it (`ctxflow.retrieval.item_hashes`,
     * ADR-013): the backup join to a written chunk (`index_event.text_hash`) when the id does not match.
     */
    textHash: text("text_hash"),
    /**
     * False for an item with neither an id nor a text (`ctxflow.retrieval.item_verifiable`): it can
     * be checked against neither the index nor the source, so its lineage is `not_verifiable`.
     */
    verifiable: boolean("verifiable").notNull().default(true),
    /**
     * False when the item declared no id: its `item_ref` is then made from its text hash
     * (`hash:<hash>`) or from its position (`unverifiable:<span>:<rank>`). The catalog and the
     * metrics of identified items (M3 coverage) leave it out.
     */
    identified: boolean("identified").notNull().default(true),
    /**
     * Bounded key of the declared `ctxflow.source_id` (`sourceKeyOf`): joins `source_event.source_id`
     * (M12 lineage). Null when the item declares no source id.
     */
    sourceKey: text("source_key"),
    /**
     * md5 of the C1 `source_id` (`''` when none), generated by the database: the catalog finds the
     * items of a document by it (migration 0021; see there for why a hash column and not an
     * expression index).
     */
    sourceMd5: text("source_md5")
      .notNull()
      .generatedAlwaysAs(
        sql`md5(coalesce(nullif(declared_c1 ->> 'ctxflow.source_id', ''), ''))`,
      ),
    ...derived,
    ...perTraceEvidence,
  },
  (t) => [
    index("context_item_source_md5_idx").on(
      t.tenantId,
      t.projectId,
      t.sourceMd5,
    ),
    // Serve the consumers of an artifact (7-3): the items that name it by id, and the ones that carry its text hash.
    index("context_item_item_ref_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.itemRef)
      .where(sql`${t.identified}`),
    index("context_item_text_hash_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.textHash)
      .where(sql`${t.textHash} is not null`),
    environmentFk("context_item_environment_fk", t),
    chainIdUnique("context_item_chain_id_uq", t),
    parentFk("context_item_tool_call_fk", t, t.toolCallId, toolCall).onDelete(
      "cascade",
    ),
    uniqueIndex("context_item_key_uq").on(t.toolCallId, t.rank),
    // Serves "has the environment read a record" (Data received): only the record rows are in it.
    index("context_item_record_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.id)
      .where(sql`${t.kind} = 'record'`),
  ],
);

/** First and last time a capability signal (§2.5) reached the environment. */
export const environmentSignal = pgTable(
  "environment_signal",
  {
    id: id(),
    ...chainKey,
    signal: signalKind("signal").notNull(),
    /** Null when no supporting row has a time. */
    firstSeen: timestamp("first_seen", { withTimezone: true }),
    lastSeen: timestamp("last_seen", { withTimezone: true }),
    /**
     * Coverage as units that carry the signal over units that could (e.g. 3 of 5 turns); both
     * null when the signal has no denominator. Never a percentage: the reader can say "3 of 5".
     */
    coverageNum: bigint("coverage_num", { mode: "number" }),
    coverageDen: bigint("coverage_den", { mode: "number" }),
    ...derived,
    ...aggregateEvidence,
  },
  (t) => [
    environmentFk("environment_signal_environment_fk", t),
    check(
      "environment_signal_coverage_ck",
      sql`(${t.coverageNum} is null and ${t.coverageDen} is null) or (${t.coverageNum} is not null and ${t.coverageDen} is not null and ${t.coverageNum} >= 0 and ${t.coverageNum} <= ${t.coverageDen} and ${t.coverageDen} > 0)`,
    ),
    uniqueIndex("environment_signal_key_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.signal,
    ),
  ],
);

/**
 * What one trace adds to the S1-S6 signals of its environment (M06 T7): one row per (signal,
 * trace), computed from the canonical rows of the trace and replaced whenever the trace is
 * rebuilt. `environment_signal` is the sum of its contributions (counts add up, times and seqs
 * are min and max found by the indexes below), so a batch costs O(touched traces), not O(the
 * environment). A trace has one turn, so its seqs belong to it alone and `evidence_count`
 * adds up exactly. `n_support` counts supporting rows (the signal is present when some trace has
 * one); `cov_num` / `cov_den` are the trace's share of the coverage; the times and seqs are
 * null when nothing supports the signal in the trace or the turn has no time.
 */
export const signalContribution = pgTable(
  "signal_contribution",
  {
    ...chainKey,
    /**
     * Text, not the `signal_kind` enum: `enum_eq` is not leakproof, so under RLS an equality on an
     * enum column cannot be an index condition and the min/max lookups would scan the signal.
     */
    signal: text("signal", { enum: DERIVED_SIGNALS }).notNull(),
    traceId: text("trace_id").notNull(),
    nSupport: bigint("n_support", { mode: "number" }).notNull(),
    covNum: bigint("cov_num", { mode: "number" }).notNull(),
    covDen: bigint("cov_den", { mode: "number" }).notNull(),
    firstSeen: timestamp("first_seen", { withTimezone: true }),
    lastSeen: timestamp("last_seen", { withTimezone: true }),
    firstSeq: bigint("first_seq", { mode: "number" }),
    lastSeq: bigint("last_seq", { mode: "number" }),
    evidenceCount: bigint("evidence_count", { mode: "number" }).notNull(),
  },
  (t) => {
    const scope = [t.tenantId, t.projectId, t.environmentId, t.signal] as const;
    return [
      environmentFk("signal_contribution_environment_fk", t),
      check(
        "signal_contribution_signal_ck",
        sql`${t.signal} in (${sql.join(
          DERIVED_SIGNALS.map((signal) => sql.raw(`'${signal}'`)),
          sql`, `,
        )})`,
      ),
      primaryKey({
        name: "signal_contribution_pk",
        columns: [...scope, t.traceId],
      }),
      index("signal_contribution_first_seen_idx")
        .on(...scope, t.firstSeen)
        .where(sql`${t.firstSeen} is not null`),
      index("signal_contribution_last_seen_idx")
        .on(...scope, t.lastSeen)
        .where(sql`${t.lastSeen} is not null`),
      index("signal_contribution_first_seq_idx")
        .on(...scope, t.firstSeq)
        .where(sql`${t.nSupport} > 0`),
      index("signal_contribution_last_seq_idx")
        .on(...scope, t.lastSeq)
        .where(sql`${t.nSupport} > 0`),
    ];
  },
);

/**
 * Last ledger `seq` the normalizer has processed, per chain, and the state of its retries. A run
 * that fails leaves `last_seq` where it was (nothing is skipped) and sets the backoff columns.
 */
export const normalizeCursor = pgTable(
  "normalize_cursor",
  {
    ...chainKey,
    lastSeq: bigint("last_seq", { mode: "number" }).notNull().default(0),
    updatedAt: timestamp("updated_at", { withTimezone: true })
      .defaultNow()
      .notNull(),
    /** Consecutive failed runs since the last success; 0 when healthy. */
    attempts: integer("attempts").notNull().default(0),
    /** Name and Postgres code of the last failure; never a message or payload. */
    lastError: text("last_error"),
    failedAt: timestamp("failed_at", { withTimezone: true }),
    /** Earliest time the next run may start (exponential backoff); null when healthy. */
    retryAt: timestamp("retry_at", { withTimezone: true }),
    /**
     * `AdapterRegistry.versionTag()` of the code that wrote the derived rows; when it differs
     * from the running code the runner resets the chain and replays the ledger. Null: not known.
     */
    adapterTag: text("adapter_tag"),
  },
  (t) => [
    primaryKey({ columns: [t.tenantId, t.projectId, t.environmentId] }),
    environmentFk("normalize_cursor_environment_fk", t),
  ],
);

/**
 * "Why does the core say this?" (core-architecture §4.2): one row per (aggregate entity, ledger
 * `seq`) that justified it. The normalizer only inserts (`ON CONFLICT DO NOTHING`), O(new spans)
 * per batch; rows go away with a reset. `entity_id` is polymorphic (`entity_kind` picks the
 * table), so there is no foreign key to it.
 */
export const evidenceLink = pgTable(
  "evidence_link",
  {
    ...chainKey,
    entityKind: entityKind("entity_kind").notNull(),
    entityId: bigint("entity_id", { mode: "number" }).notNull(),
    seq: bigint("seq", { mode: "number" }).notNull(),
  },
  (t) => [
    primaryKey({
      name: "evidence_link_pk",
      columns: [
        t.tenantId,
        t.projectId,
        t.environmentId,
        t.entityKind,
        t.entityId,
        t.seq,
      ],
    }),
    environmentFk("evidence_link_environment_fk", t),
    // Serves the erasure of a trace set (by the `seq` of its spans); ADR-021.
    index("evidence_link_seq_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.seq,
    ),
  ],
);

/**
 * Ledger events the normalizer gave up on (dead letter): a span that kept failing after the
 * retries, found by bisecting the failing batch. The cursor moved past it; `resetNormalization`
 * clears the table so the next run retries them. Error code only, never payload.
 */
export const normalizeSkipped = pgTable(
  "normalize_skipped",
  {
    ...chainKey,
    seq: bigint("seq", { mode: "number" }).notNull(),
    /** Name and Postgres code of the failure. */
    errorCode: text("error_code").notNull(),
    /** Adapters of the registry that ran, `name@version` joined by commas. */
    adapterVersion: text("adapter_version").notNull(),
    skippedAt: timestamp("skipped_at", { withTimezone: true })
      .defaultNow()
      .notNull(),
  },
  (t) => [
    primaryKey({
      name: "normalize_skipped_pk",
      columns: [t.tenantId, t.projectId, t.environmentId, t.seq],
    }),
    environmentFk("normalize_skipped_environment_fk", t),
  ],
);
