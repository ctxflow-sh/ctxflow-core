import {
  check,
  foreignKey,
  index,
  jsonb,
  pgTable,
  text,
  timestamp,
  unique,
  uniqueIndex,
} from "drizzle-orm/pg-core";
import { sql } from "drizzle-orm";
import { user } from "./auth";
import { environment } from "./tenancy";

/** Columns that place a control-plane row in its environment (the RLS keys). */
const scopeColumns = () => ({
  tenantId: text("tenant_id").notNull(),
  projectId: text("project_id").notNull(),
  environmentId: text("environment_id").notNull(),
});

/** Author and creation time of a control-plane row. */
const authorColumns = () => ({
  createdBy: text("created_by").references(() => user.id, {
    onDelete: "set null",
  }),
  createdAt: timestamp("created_at", { withTimezone: true })
    .defaultNow()
    .notNull(),
});

/**
 * Control plane: observer adapters per environment (M11 T5). RLS (`tenant_project_isolation`),
 * the immutability trigger of published versions and the guards live in migration
 * 0029_adapters.sql, NOT in this schema.
 *
 * Unused since the worker was retired (ADR-013, M13 T11): no code reads or writes these tables.
 * They stay declared here so `drizzle-kit generate` does not drop them before the migration that
 * removes them on purpose (knip ignores the unused exports of this file until then).
 */
export const adapter = pgTable(
  "adapter",
  {
    id: text("id").primaryKey(),
    ...scopeColumns(),
    name: text("name").notNull(),
    kind: text("kind").notNull(),
    ...authorColumns(),
  },
  (table) => [
    foreignKey({
      columns: [table.tenantId, table.projectId, table.environmentId],
      foreignColumns: [
        environment.tenantId,
        environment.projectId,
        environment.id,
      ],
      name: "adapter_tenant_project_environment_fk",
    }),
    uniqueIndex("adapter_environment_name_uq").on(
      table.environmentId,
      table.name,
    ),
    // Target of the composite FK from adapter_version.
    unique("adapter_chain_id_uq").on(
      table.tenantId,
      table.projectId,
      table.environmentId,
      table.id,
    ),
  ],
);

/**
 * Version of an adapter: at most one `draft` (mutable), any number of `published` versions
 * (immutable: a trigger rejects UPDATE and DELETE on them). `signature` is the base64 Ed25519
 * signature over the JCS bytes of `document`, made by the key `key_id`.
 */
export const adapterVersion = pgTable(
  "adapter_version",
  {
    id: text("id").primaryKey(),
    ...scopeColumns(),
    adapterId: text("adapter_id").notNull(),
    status: text("status").notNull(),
    document: jsonb("document").notNull(),
    digest: text("digest"),
    configVersion: text("config_version"),
    signature: text("signature"),
    keyId: text("key_id"),
    schemaId: text("schema_id"),
    ...authorColumns(),
    publishedAt: timestamp("published_at", { withTimezone: true }),
  },
  (table) => [
    foreignKey({
      columns: [
        table.tenantId,
        table.projectId,
        table.environmentId,
        table.adapterId,
      ],
      foreignColumns: [
        adapter.tenantId,
        adapter.projectId,
        adapter.environmentId,
        adapter.id,
      ],
      name: "adapter_version_adapter_fk",
    }),
    check(
      "adapter_version_status_ck",
      sql`${table.status} in ('draft', 'published')`,
    ),
    check(
      "adapter_version_published_ck",
      sql`${table.status} = 'draft' or (${table.digest} is not null and ${table.configVersion} is not null
        and ${table.signature} is not null and ${table.keyId} is not null and ${table.schemaId} is not null and ${table.publishedAt} is not null)`,
    ),
    uniqueIndex("adapter_version_one_draft_uq")
      .on(table.adapterId)
      .where(sql`${table.status} = 'draft'`),
    uniqueIndex("adapter_version_config_version_uq")
      .on(table.adapterId, table.configVersion)
      .where(sql`${table.status} = 'published'`),
    index("adapter_version_published_idx")
      .on(table.environmentId, table.adapterId, table.publishedAt)
      .where(sql`${table.status} = 'published'`),
  ],
);
