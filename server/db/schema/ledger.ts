import { sql } from "drizzle-orm";
import {
  bigint,
  date,
  foreignKey,
  index,
  jsonb,
  pgTable,
  primaryKey,
  text,
  timestamp,
  uniqueIndex,
} from "drizzle-orm/pg-core";
import { chainKey, environmentFk } from "./agent";
import { organization } from "./auth";
import { environment } from "./tenancy";

/**
 * Append-only evidence ledger (M05 T9). One chain per (tenant, project, environment); `seq` is
 * gapless per chain and `hash` = sha256(prev_hash || canonical_json(envelope)), the envelope
 * binding tenant, project, environment, seq, kind, received_at and payload (see
 * `server/ledger/canonical.ts`). `kind` is `span`, `resource` or `scope`: resource and scope
 * events are stored once per distinct content and spans reference them by `content_hash`. RLS (separate SELECT and INSERT policies, no UPDATE or DELETE
 * policy), the `REVOKE UPDATE, DELETE, TRUNCATE` from the app role and the head table policies
 * live in migration 0006_ledger_rls.sql, NOT here. Access only through `server/ledger/`.
 *
 * The foreign key to `environment` has no cascade: an environment with evidence cannot be
 * deleted. Retention (ADR-021) deletes the oldest rows through a privileged function and keeps
 * the floor in `evidence_chain_floor`.
 *
 * Day epoch: a resource or scope is reused only if the chain received it the same UTC day, so
 * the resource and scope of a span are always in the same UTC day as the span, and a prefix cut
 * at a day boundary never leaves a remaining span with a deleted resource or scope.
 */
export const evidenceEvent = pgTable(
  "evidence_event",
  {
    id: bigint("id", { mode: "number" })
      .primaryKey()
      .generatedAlwaysAsIdentity(),
    tenantId: text("tenant_id").notNull(),
    projectId: text("project_id").notNull(),
    environmentId: text("environment_id").notNull(),
    seq: bigint("seq", { mode: "number" }).notNull(),
    kind: text("kind").notNull(),
    receivedAt: timestamp("received_at", { withTimezone: true })
      .defaultNow()
      .notNull(),
    eventTime: timestamp("event_time", { withTimezone: true }),
    /** Null for `resource` and `scope` events. */
    traceId: text("trace_id"),
    spanId: text("span_id"),
    /** SHA-256 hex of the canonical payload; resource and scope events are unique per chain by it. */
    contentHash: text("content_hash").notNull(),
    payload: jsonb("payload").notNull(),
    hash: text("hash").notNull(),
    prevHash: text("prev_hash"),
    /**
     * Set when the row is a tombstone (end-user erasure, ADR-021): `payload` is replaced and
     * `trace_id`, `span_id` and `event_time` are null; `hash`, `content_hash`, `seq` and
     * `received_at` stay, so the chain still links. Only `ctxflow_erasure_step` writes it.
     */
    redactedAt: timestamp("redacted_at", { withTimezone: true }),
  },
  (table) => [
    foreignKey({
      columns: [table.tenantId, table.projectId, table.environmentId],
      foreignColumns: [
        environment.tenantId,
        environment.projectId,
        environment.id,
      ],
      name: "evidence_event_tenant_project_environment_fk",
    }),
    uniqueIndex("evidence_event_chain_seq_uq").on(
      table.tenantId,
      table.projectId,
      table.environmentId,
      table.seq,
    ),
    /**
     * Lookup of a stored resource or scope by content, newest copy first (`seq` last, so the
     * latest copy is one backward probe). Not unique: the content is stored once per UTC day
     * (ADR-021), so the same content can appear on several days.
     */
    index("evidence_event_content_idx")
      .on(
        table.tenantId,
        table.projectId,
        table.environmentId,
        table.kind,
        table.contentHash,
        table.seq,
      )
      .where(sql`${table.kind} <> 'span'`),
    /** Retention: finds the first event received at or after the cut without walking the prefix. */
    index("evidence_event_received_idx").on(
      table.tenantId,
      table.projectId,
      table.environmentId,
      table.receivedAt,
      table.seq,
    ),
    index("evidence_event_trace_idx").on(
      table.tenantId,
      table.projectId,
      table.traceId,
    ),
    /** Normalizer: all spans of a trace in a chain, in `seq` order. */
    index("evidence_event_chain_trace_seq_idx").on(
      table.tenantId,
      table.projectId,
      table.environmentId,
      table.traceId,
      table.seq,
    ),
  ],
);

/** Last appended event of each chain; locked `FOR UPDATE` to serialize appends per chain. */
export const evidenceChainHead = pgTable(
  "evidence_chain_head",
  {
    tenantId: text("tenant_id").notNull(),
    projectId: text("project_id").notNull(),
    environmentId: text("environment_id").notNull(),
    seq: bigint("seq", { mode: "number" }).notNull(),
    hash: text("hash"),
  },
  (table) => [
    primaryKey({
      columns: [table.tenantId, table.projectId, table.environmentId],
    }),
    foreignKey({
      columns: [table.tenantId, table.projectId, table.environmentId],
      foreignColumns: [
        environment.tenantId,
        environment.projectId,
        environment.id,
      ],
      name: "evidence_chain_head_tenant_project_environment_fk",
    }),
  ],
);

/**
 * Floor of a chain after a retention cut (ADR-021): the `seq` and `hash` of the last deleted
 * event, so the first remaining row (`prev_hash` = floor `hash`) still links to it, and the
 * `received_at` of that event. One row per chain, written only by `ctxflow_ledger_trim` (migration
 * 0076); the app role can only read it. Absent for a chain that never had a cut.
 */
export const evidenceChainFloor = pgTable(
  "evidence_chain_floor",
  {
    ...chainKey,
    seq: bigint("seq", { mode: "number" }).notNull(),
    hash: text("hash").notNull(),
    /** `received_at` of the floor event: spans of that UTC day may reference what the cut deleted. */
    receivedAt: timestamp("received_at", { withTimezone: true }).notNull(),
    /** When the last cut moved the floor. */
    cutAt: timestamp("cut_at", { withTimezone: true }).defaultNow().notNull(),
  },
  (t) => [
    primaryKey({ columns: [t.tenantId, t.projectId, t.environmentId] }),
    environmentFk(
      "evidence_chain_floor_tenant_project_environment_fk",
      t,
    ).onDelete("cascade"),
  ],
);

/**
 * Spans ingested per chain and UTC month (0.4.0 volume). Upserted in the transaction of
 * `appendSpans`; the organization's month total is the sum over its rows. RLS by tenant only
 * (the total spans projects); migration 0077.
 */
export const usageCounter = pgTable(
  "usage_counter",
  {
    ...chainKey,
    /** First day of the UTC month. */
    month: date("month", { mode: "string" }).notNull(),
    spans: bigint("spans", { mode: "number" }).notNull().default(0),
  },
  (t) => [
    primaryKey({
      columns: [t.tenantId, t.projectId, t.environmentId, t.month],
    }),
    environmentFk("usage_counter_environment_fk", t).onDelete("cascade"),
  ],
);

/**
 * Uses of a named limit per organization and UTC period (e.g. `export.per_day` by day). Generic:
 * a new rate limit adds a name, not a table. RLS by tenant, deleted with the organization (cascade); migration 0077.
 */
export const limitCounter = pgTable(
  "limit_counter",
  {
    tenantId: text("tenant_id")
      .notNull()
      .references(() => organization.id, { onDelete: "cascade" }),
    name: text("name").notNull(),
    period: date("period", { mode: "string" }).notNull(),
    used: bigint("used", { mode: "number" }).notNull().default(0),
  },
  (t) => [primaryKey({ columns: [t.tenantId, t.name, t.period] })],
);
