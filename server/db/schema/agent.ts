import { sql } from "drizzle-orm";
import {
  bigint,
  boolean,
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
  type AnyPgColumn,
} from "drizzle-orm/pg-core";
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

/** Capability signals of core-architecture §2.5. */
export const signalKind = pgEnum("signal_kind", [
  "S1",
  "S2",
  "S3",
  "S4",
  "S5",
  "S6",
  "S7",
  "S8",
  "S9",
  "S10",
  "S11",
]);

/** Chain key columns shared by every table. */
const chainKey = {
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
function environmentFk(name: string, table: ChainKeyColumns) {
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

/** Common columns of every derived row. */
const derived = {
  createdAt: timestamp("created_at", { withTimezone: true })
    .defaultNow()
    .notNull(),
  confidence: confidence("confidence").notNull(),
  /** How the value was obtained, e.g. `declared` (attribute), `joined` (same trace). */
  method: text("method").notNull(),
  adapter: text("adapter").notNull(),
  adapterVersion: text("adapter_version").notNull(),
  /** `evidence_event.seq` values (same chain) that justify the row. */
  evidenceIds: bigint("evidence_ids", { mode: "number" })
    .array()
    .notNull()
    .default(sql`'{}'::bigint[]`),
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
  },
  (t) => [
    environmentFk("agent_environment_fk", t),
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
  },
  (t) => [
    environmentFk("principal_environment_fk", t),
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
    agentId: bigint("agent_id", { mode: "number" }).references(() => agent.id, {
      onDelete: "set null",
    }),
    principalId: bigint("principal_id", { mode: "number" }).references(
      () => principal.id,
      { onDelete: "set null" },
    ),
    firstSeen: timestamp("first_seen", { withTimezone: true }).notNull(),
    lastSeen: timestamp("last_seen", { withTimezone: true }).notNull(),
    ...derived,
  },
  (t) => [
    environmentFk("conversation_environment_fk", t),
    uniqueIndex("conversation_key_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.conversationKey,
    ),
  ],
);

/** A turn: one trace with a root agent span. */
export const turn = pgTable(
  "turn",
  {
    id: id(),
    ...chainKey,
    conversationId: bigint("conversation_id", { mode: "number" }).references(
      () => conversation.id,
      { onDelete: "set null" },
    ),
    agentId: bigint("agent_id", { mode: "number" }).references(() => agent.id, {
      onDelete: "set null",
    }),
    /** Order inside the conversation (by start time); null without a conversation. */
    seq: integer("seq"),
    traceId: text("trace_id").notNull(),
    rootSpanId: text("root_span_id").notNull(),
    startedAt: timestamp("started_at", { withTimezone: true }),
    endedAt: timestamp("ended_at", { withTimezone: true }),
    tokensIn: bigint("tokens_in", { mode: "number" }),
    tokensOut: bigint("tokens_out", { mode: "number" }),
    /** `ok`, `error` or `unset`. */
    status: text("status"),
    /** Watermark: no more spans of the trace are expected. */
    closed: boolean("closed").notNull().default(false),
    ...derived,
  },
  (t) => [
    environmentFk("turn_environment_fk", t),
    uniqueIndex("turn_key_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.traceId,
      t.rootSpanId,
    ),
    index("turn_conversation_idx").on(t.conversationId, t.seq),
  ],
);

/** A tool call made during a turn. */
export const toolCall = pgTable(
  "tool_call",
  {
    id: id(),
    ...chainKey,
    turnId: bigint("turn_id", { mode: "number" })
      .notNull()
      .references(() => turn.id, { onDelete: "cascade" }),
    toolName: text("tool_name").notNull(),
    /** `client` or `server`. */
    side: text("side").notNull(),
    /** Span id of the call. */
    spanRef: text("span_ref").notNull(),
    status: text("status"),
    /** Pairing of the client and server side of the same call. */
    pairId: text("pair_id"),
    ...derived,
  },
  (t) => [
    environmentFk("tool_call_environment_fk", t),
    uniqueIndex("tool_call_key_uq").on(t.turnId, t.spanRef),
  ],
);

/** A document, chunk or record that a tool call returned. Resolution against the index is M12. */
export const contextItem = pgTable(
  "context_item",
  {
    id: id(),
    ...chainKey,
    toolCallId: bigint("tool_call_id", { mode: "number" })
      .notNull()
      .references(() => toolCall.id, { onDelete: "cascade" }),
    rank: integer("rank").notNull(),
    /** `chunk`, `record` or `resource`. */
    kind: text("kind").notNull(),
    /** chunk_id or record_key as declared. */
    itemRef: text("item_ref").notNull(),
    score: doublePrecision("score"),
    /** What the span declared about the item (C1), as received. */
    declaredC1: jsonb("declared_c1"),
    /** Hash of the content made at the edge (S6). */
    contentHash: text("content_hash"),
    ...derived,
  },
  (t) => [
    environmentFk("context_item_environment_fk", t),
    uniqueIndex("context_item_key_uq").on(t.toolCallId, t.rank),
  ],
);

/** First and last time a capability signal (§2.5) reached the environment. */
export const environmentSignal = pgTable(
  "environment_signal",
  {
    id: id(),
    ...chainKey,
    signal: signalKind("signal").notNull(),
    firstSeen: timestamp("first_seen", { withTimezone: true }).notNull(),
    lastSeen: timestamp("last_seen", { withTimezone: true }).notNull(),
    /** Share (0..1) of the units that carry the signal, when it has a denominator. */
    coverage: doublePrecision("coverage"),
    ...derived,
  },
  (t) => [
    environmentFk("environment_signal_environment_fk", t),
    uniqueIndex("environment_signal_key_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.signal,
    ),
  ],
);

/** Last ledger `seq` the normalizer has processed, per chain. */
export const normalizeCursor = pgTable(
  "normalize_cursor",
  {
    ...chainKey,
    lastSeq: bigint("last_seq", { mode: "number" }).notNull().default(0),
    updatedAt: timestamp("updated_at", { withTimezone: true })
      .defaultNow()
      .notNull(),
  },
  (t) => [
    primaryKey({ columns: [t.tenantId, t.projectId, t.environmentId] }),
    environmentFk("normalize_cursor_environment_fk", t),
  ],
);
