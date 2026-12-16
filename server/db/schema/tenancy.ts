import { sql } from "drizzle-orm";
import {
  type AnyPgColumn,
  boolean,
  check,
  foreignKey,
  index,
  integer,
  jsonb,
  pgTable,
  text,
  timestamp,
  unique,
  uniqueIndex,
} from "drizzle-orm/pg-core";
import { PROJECT_KINDS } from "../../../shared/project-kind";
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
     * «Store text»: content attributes are accepted and kept in `span_text`. When off,
     * the content is dropped and the span is accepted.
     */
    storeText: boolean("store_text").notNull().default(true),
    /** Days the text is kept, from its arrival; the sweep deletes it after. */
    textRetentionDays: integer("text_retention_days").notNull().default(30),
    /**
     * Soft delete: set by `markDeleted`. The row policy hides a deleted project, so it is
     * gone for the app at once; `purge:sweep` deletes it for good after the grace period.
     */
    deletedAt: timestamp("deleted_at", { withTimezone: true }),
    /** `demo` for the sample project of the demo agent (one per organization), `standard` otherwise. */
    kind: text("kind", { enum: PROJECT_KINDS }).notNull().default("standard"),
  },
  (table) => [
    uniqueIndex("project_tenant_slug_uq").on(table.tenantId, table.slug),
    uniqueIndex("project_tenant_demo_uq")
      .on(table.tenantId)
      .where(sql`${table.kind} = 'demo'`),
    check("project_kind_ck", sql`${table.kind} in ('standard', 'demo')`),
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
     * Attributes the ingest left out (unknown `ctxflow.*` keys, over a limit), one bucket
     * per UTC day of the last 7 with the count and the most frequent keys per reason, and
     * `writtenAt`. Written at most once a minute (`recordIgnoredAttributes`, `server/environments/environments.service.ts`).
     */
    ignoredAttributes: jsonb("ignored_attributes").default({}).notNull(),
    /** Soft delete, as `project.deleted_at`; a deleted environment accepts no key and no read. */
    deletedAt: timestamp("deleted_at", { withTimezone: true }),
    /**
     * Days the evidence ledger and what derives from it are kept; null keeps it forever.
     * The scheduled task `ledger:sweep` deletes the older days.
     */
    ledgerRetentionDays: integer("ledger_retention_days"),
  },
  (table) => [
    check(
      "environment_ledger_retention_ck",
      sql`${table.ledgerRetentionDays} is null or ${table.ledgerRetentionDays} between 1 and 3650`,
    ),
    check(
      "environment_ignored_attributes_ck",
      sql`jsonb_typeof(${table.ignoredAttributes}) = 'object'`,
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
 * Project API keys: several active keys per environment. Only the SHA-256 hex of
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
    /** The key that replaced this one in a rotation (0045); the old key works until it is revoked. */
    replacedById: text("replaced_by_id").references(
      (): AnyPgColumn => apiKey.id,
      { onDelete: "set null" },
    ),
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

/**
 * Marker of an organization being deleted. Better Auth owns `organization`, so the
 * marker has its own table. Deleting the organization also marks its projects and environments.
 * RLS and grants (the app role only reads; `ctxflow_mark_deleted` writes) live in migration 0075.
 */
export const organizationDeletion = pgTable("organization_deletion", {
  tenantId: text("tenant_id")
    .primaryKey()
    .references(() => organization.id, { onDelete: "cascade" }),
  requestedAt: timestamp("requested_at", { withTimezone: true })
    .defaultNow()
    .notNull(),
  requestedBy: text("requested_by"),
});

/**
 * Audit of deletions, insert only: the app role has no UPDATE and no DELETE. A
 * `requested` row is written by `markDeleted`; a `purged` row by each batch of the purge function
 * (`complete` on the last one); a `cancelled` row by a restore or by the cancel of an end-user
 * erasure. No foreign keys: the rows outlive what they describe.
 */
export const purgeAudit = pgTable(
  "purge_audit",
  {
    id: text("id").primaryKey(),
    event: text("event").notNull(),
    scope: text("scope").notNull(),
    tenantId: text("tenant_id").notNull(),
    projectId: text("project_id"),
    environmentId: text("environment_id"),
    requestedBy: text("requested_by"),
    requestedAt: timestamp("requested_at", { withTimezone: true }),
    purgedAt: timestamp("purged_at", { withTimezone: true }),
    /** Rows deleted by this batch, per table. */
    rowCounts: jsonb("row_counts").default({}).notNull(),
    complete: boolean("complete").notNull().default(false),
  },
  (table) => [
    check(
      "purge_audit_event_ck",
      sql`${table.event} in ('requested', 'purged', 'cancelled', 'expedited')`,
    ),
    check(
      "purge_audit_scope_ck",
      sql`${table.scope} in ('environment', 'project', 'organization', 'end_user')`,
    ),
    index("purge_audit_tenant_idx").on(table.tenantId, table.requestedAt),
  ],
);
