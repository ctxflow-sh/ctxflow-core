import {
  foreignKey,
  index,
  pgTable,
  text,
  timestamp,
  unique,
  uniqueIndex,
} from "drizzle-orm/pg-core";
import { organization, user } from "./auth";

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

/**
 * Project API keys (ADR-004): several active keys per environment. Only the SHA-256 hex of
 * the full secret is stored (`hash`); `prefix` is the visible part shown in lists. RLS and the
 * `ctxflow_resolve_api_key` lookup live in migration 0004_api_key_rls.sql.
 */
export const apiKey = pgTable(
  "api_key",
  {
    id: text("id").primaryKey(),
    tenantId: text("tenant_id")
      .notNull()
      .references(() => organization.id, { onDelete: "cascade" }),
    projectId: text("project_id").notNull(),
    environmentId: text("environment_id").notNull(),
    name: text("name").notNull(),
    prefix: text("prefix").notNull(),
    hash: text("hash").notNull(),
    createdBy: text("created_by").references(() => user.id, {
      onDelete: "set null",
    }),
    createdAt: timestamp("created_at", { withTimezone: true })
      .defaultNow()
      .notNull(),
    lastUsedAt: timestamp("last_used_at", { withTimezone: true }),
    revokedAt: timestamp("revoked_at", { withTimezone: true }),
    /** Last 401 of ingestion attributed to this key (`ctxflow_record_api_key_rejection`, 0036). */
    lastRejectedAt: timestamp("last_rejected_at", { withTimezone: true }),
    lastRejectionReason: text("last_rejection_reason"),
  },
  (table) => [
    foreignKey({
      columns: [table.tenantId, table.projectId, table.environmentId],
      foreignColumns: [
        environment.tenantId,
        environment.projectId,
        environment.id,
      ],
      name: "api_key_tenant_project_environment_fk",
    }).onDelete("cascade"),
    uniqueIndex("api_key_hash_uq").on(table.hash),
    index("api_key_environment_idx").on(table.environmentId),
    index("api_key_prefix_idx").on(table.prefix),
  ],
);
