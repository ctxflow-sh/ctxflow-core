import { sql } from "drizzle-orm";
import {
  boolean,
  check,
  foreignKey,
  index,
  integer,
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
    /**
     * «Store text» (ADR-014): content attributes are accepted and kept in `span_text`. When off,
     * ingestion rejects content as the custody guard of ADR-006 did.
     */
    storeText: boolean("store_text").notNull().default(true),
    /** Days the text is kept, from its arrival; the sweep deletes it after. */
    textRetentionDays: integer("text_retention_days").notNull().default(30),
  },
  (table) => [
    uniqueIndex("project_tenant_slug_uq").on(table.tenantId, table.slug),
    // Target of the composite FK from environment: keeps tenant_id consistent.
    unique("project_tenant_id_id_uq").on(table.tenantId, table.id),
    check(
      "project_text_retention_ck",
      sql`${table.textRetentionDays} between 1 and 3650`,
    ),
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
    /**
     * Custody mode the SDK last declared (`ctxflow.custody.mode` resource attribute: `off`, `on`
     * or `collector`); null until a producer declares it.
     */
    custodyMode: text("custody_mode"),
    /**
     * Key id (`ctxflow.custody.key_id`, 8 hex, not secret) the agent side last declared; null
     * until one does. The ingestion side apart: two different ids mean values that do not join.
     */
    custodyKeyIdAgent: text("custody_key_id_agent"),
    /** Key id the ingestion side (a process that sends `ingest.*` spans) last declared. */
    custodyKeyIdIngestion: text("custody_key_id_ingestion"),
  },
  (table) => [
    check(
      "environment_custody_mode_ck",
      sql`${table.custodyMode} in ('off', 'on', 'collector')`,
    ),
    check(
      "environment_custody_key_id_ck",
      sql`${table.custodyKeyIdAgent} ~ '^[0-9a-f]{8}$' and ${table.custodyKeyIdIngestion} ~ '^[0-9a-f]{8}$'`,
    ),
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
