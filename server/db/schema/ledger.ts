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
 * gapless per chain and `hash` = sha256(prev_hash || canonical_json(payload)) (see
 * `server/ledger/canonical.ts`). RLS (separate SELECT and INSERT policies, no UPDATE or DELETE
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
    traceId: text("trace_id").notNull(),
    spanId: text("span_id").notNull(),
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
    index("evidence_event_trace_idx").on(
      table.tenantId,
      table.projectId,
      table.traceId,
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
