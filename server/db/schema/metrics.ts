import { bigint, pgView, text, timestamp } from "drizzle-orm/pg-core";

/**
 * Read-only view `metric_turn` of the usage analytics (it unions `metric_m3`, `metric_m4`, `metric_m5`, `metric_m8`) (M07 T6, migration 0020_metric_views.sql): one row per
 * turn and metric with the numerator and the denominator it adds. They read only derived tables
 * and run with the caller's RLS (`security_invoker`). `.existing()`: the migration creates them.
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
