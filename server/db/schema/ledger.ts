import { sql } from "drizzle-orm";
import {
  bigint,
  foreignKey,
  index,
  jsonb,
  pgTable,
  primaryKey,
  text,
  timestamp,
  uniqueIndex,
} from "drizzle-orm/pg-core";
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
 * deleted (retention is a later milestone).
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
    uniqueIndex("evidence_event_content_uq")
      .on(
        table.tenantId,
        table.projectId,
        table.environmentId,
        table.kind,
        table.contentHash,
      )
      .where(sql`${table.kind} <> 'span'`),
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
    /**
     * Normalizer (M14b T2): the `ctxflow.usage` spans that name a turn by their first span link,
     * to know whether an SDK or collector verdict speaks for it.
     */
    index("evidence_event_usage_link_idx")
      .on(
        table.tenantId,
        table.projectId,
        table.environmentId,
        sql`(${table.payload} -> 'span' -> 'links' -> 0 ->> 'traceId')`,
      )
      .where(
        sql`${table.kind} = 'span' and ${table.payload} -> 'span' ->> 'name' = 'ctxflow.usage'`,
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
