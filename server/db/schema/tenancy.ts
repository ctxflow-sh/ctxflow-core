import {
  foreignKey,
  pgTable,
  text,
  timestamp,
  unique,
  uniqueIndex,
} from "drizzle-orm/pg-core";
import { organization } from "./auth";

/**
 * Tenancy tables: organization (tenant) → project (isolation boundary) →
 * environment. Every row carries `tenant_id` (the organization id) so RLS
 * policies can filter on it directly, without joins.
 *
 * Row-level security (ENABLE/FORCE and the `tenant_isolation` policies) and the app role
 * grants live in migration 0002_rls_app_role.sql, NOT in this Drizzle schema. Never use
 * `drizzle-kit push`: it would not create them. Access only through `withTenant()`.
 */
export const project = pgTable(
  "project",
  {
    id: text("id").primaryKey(),
    tenantId: text("tenant_id")
      .notNull()
      .references(() => organization.id, { onDelete: "cascade" }),
    name: text("name").notNull(),
    slug: text("slug").notNull(),
    createdAt: timestamp("created_at", { withTimezone: true })
      .defaultNow()
      .notNull(),
  },
  (table) => [
    uniqueIndex("project_tenant_slug_uq").on(table.tenantId, table.slug),
    // Target of the composite FK from environment: keeps tenant_id consistent.
    unique("project_tenant_id_id_uq").on(table.tenantId, table.id),
  ],
);

export const environment = pgTable(
  "environment",
  {
    id: text("id").primaryKey(),
    tenantId: text("tenant_id")
      .notNull()
      .references(() => organization.id, { onDelete: "cascade" }),
    projectId: text("project_id").notNull(),
    name: text("name").notNull(),
    slug: text("slug").notNull(),
    createdAt: timestamp("created_at", { withTimezone: true })
      .defaultNow()
      .notNull(),
  },
  (table) => [
    // Composite FK: an environment can never point at a project of another tenant.
    foreignKey({
      columns: [table.tenantId, table.projectId],
      foreignColumns: [project.tenantId, project.id],
      name: "environment_tenant_project_fk",
    }).onDelete("cascade"),
    uniqueIndex("environment_project_slug_uq").on(table.projectId, table.slug),
    // Also the (tenant_id, project_id) lookup index; target of future FKs (API keys).
    unique("environment_tenant_project_id_uq").on(
      table.tenantId,
      table.projectId,
      table.id,
    ),
  ],
);
