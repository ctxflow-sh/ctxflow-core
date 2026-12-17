import { pgTable, text, timestamp } from "drizzle-orm/pg-core";

/**
 * When each background sweep last started, one row per task (seeded by the migration). Not a tenant
 * table: it has no RLS and holds no tenant data. A request that reaches the database claims the
 * tasks that are due with one `update` (`server/jobs`); the app role can read and update it, not
 * insert or delete.
 */
export const jobRun = pgTable("job_run", {
  name: text("name").primaryKey(),
  startedAt: timestamp("started_at", { withTimezone: true }).notNull(),
});
