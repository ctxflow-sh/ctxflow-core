import {
  foreignKey,
  pgEnum,
  text,
  type AnyPgColumn,
} from "drizzle-orm/pg-core";
import { environment } from "./tenancy";

/**
 * Columns shared by the tables of the ledger and of `span`: the chain key (`tenant_id`,
 * `project_id`, `environment_id`) and the composite FK to `environment`. RLS (tenant AND project,
 * FORCE) lives in the migrations, NOT here.
 */

/** How sure a value is (core-architecture §4.3); the `*_confidence` columns of `span`. */
export const confidence = pgEnum("confidence", [
  "verified",
  "declared",
  "observed",
  "unresolved",
]);

/** Chain key columns shared by every table. */
export const chainKey = {
  tenantId: text("tenant_id").notNull(),
  projectId: text("project_id").notNull(),
  environmentId: text("environment_id").notNull(),
};

interface ChainKeyColumns {
  tenantId: AnyPgColumn;
  projectId: AnyPgColumn;
  environmentId: AnyPgColumn;
}

/** Composite FK to `environment`, so a row cannot point at another tenant's environment. */
export function environmentFk(name: string, table: ChainKeyColumns) {
  return foreignKey({
    columns: [table.tenantId, table.projectId, table.environmentId],
    foreignColumns: [
      environment.tenantId,
      environment.projectId,
      environment.id,
    ],
    name,
  });
}
