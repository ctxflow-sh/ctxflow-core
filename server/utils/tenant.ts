import { sql } from "drizzle-orm";
import type { PostgresJsDatabase } from "drizzle-orm/postgres-js";
import type * as schema from "../db/schema";
import type { TenantContext } from "./require-permission";

type Db = PostgresJsDatabase<typeof schema>;
/** Transaction handle on which the RLS settings of `withTenant` are active. */
export type TenantTx = Parameters<Parameters<Db["transaction"]>[0]>[0];

/**
 * The only way to touch tenant tables (project, environment, and every future table with
 * `tenant_id`). Runs `fn` in a transaction where `app.tenant_id` (and `app.project_id`
 * when given) are set, so the row-level security policies apply. Settings are
 * transaction-local: they cannot leak to another request on the same pooled connection.
 * Never use `useDb()` directly for tenant tables.
 */
export function withTenant<T>(
  ctx: Pick<TenantContext, "tenantId">,
  fn: (tx: TenantTx) => Promise<T>,
  options: {
    projectId?: string;
    /** Run as a read-only REPEATABLE READ transaction: one consistent snapshot for many reads. */
    snapshot?: boolean;
  } = {},
): Promise<T> {
  if (ctx.tenantId === "") throw new Error("withTenant: empty tenantId");
  if (options.projectId === "") throw new Error("withTenant: empty projectId");
  const config = options.snapshot
    ? ({ isolationLevel: "repeatable read", accessMode: "read only" } as const)
    : undefined;
  return useDb().transaction(async (tx) => {
    await tx.execute(
      sql`select set_config('app.tenant_id', ${ctx.tenantId}, true)`,
    );
    if (options.projectId !== undefined) {
      await tx.execute(
        sql`select set_config('app.project_id', ${options.projectId}, true)`,
      );
    }
    return fn(tx);
  }, config);
}
