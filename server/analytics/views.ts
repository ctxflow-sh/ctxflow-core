import { bigint, pgView, text, timestamp } from "drizzle-orm/pg-core";

/**
 * Read-only view `metric_turn` (migration 0021_metric_views): the union of `metric_m3`,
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
