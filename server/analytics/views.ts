import { bigint, pgView, text, timestamp } from "drizzle-orm/pg-core";

/**
 * Read-only view `metric_turn` (migration 0024_metric_views): the union of `metric_m3`,
 * `metric_m4`, `metric_m5` and `metric_m8`, one row per turn and metric with the numerator and
 * denominator it adds. It reads only derived tables and runs with the caller's RLS
 * (`security_invoker`). `.existing()`: the migration creates it. This file lives outside
 * `server/db/schema/` on purpose: drizzle-kit loads that directory and rejects a view it sees twice.
 */
const columns = {
  tenantId: text("tenant_id").notNull(),
  projectId: text("project_id").notNull(),
  environmentId: text("environment_id").notNull(),
  metric: text("metric").notNull(),
  turnId: bigint("turn_id", { mode: "number" }).notNull(),
  agentId: bigint("agent_id", { mode: "number" }),
  occurredAt: timestamp("occurred_at", { withTimezone: true }),
  numerator: bigint("numerator", { mode: "number" }).notNull(),
  denominator: bigint("denominator", { mode: "number" }).notNull(),
};

export const metricTurn = pgView("metric_turn", columns).existing();

/**
 * Read-only view `omission` (migration 0025_omission_view): one row per (turn, kind, subject) with
 * the reason and the evidence. Same rules as `metricTurn` (derived tables only, `security_invoker`,
 * `.existing()`).
 */
export const omission = pgView("omission", {
  tenantId: text("tenant_id").notNull(),
  projectId: text("project_id").notNull(),
  environmentId: text("environment_id").notNull(),
  turnId: bigint("turn_id", { mode: "number" }).notNull(),
  conversationId: bigint("conversation_id", { mode: "number" }),
  agentId: bigint("agent_id", { mode: "number" }),
  occurredAt: timestamp("occurred_at", { withTimezone: true }).notNull(),
  kind: text("kind").notNull(),
  subject: text("subject").notNull(),
  reasonCode: text("reason_code").notNull(),
  reason: text("reason").notNull(),
  toolCallIds: bigint("tool_call_ids", { mode: "number" }).array().notNull(),
  contextItemIds: bigint("context_item_ids", { mode: "number" })
    .array()
    .notNull(),
  usageAssessmentIds: bigint("usage_assessment_ids", { mode: "number" })
    .array()
    .notNull(),
  evidenceIds: bigint("evidence_ids", { mode: "number" }).array().notNull(),
}).existing();
