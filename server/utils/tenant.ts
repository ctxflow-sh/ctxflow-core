import { notFound } from "../errors";
import { useDb } from "./db";
import { and, eq, sql } from "drizzle-orm";
import type { PostgresJsDatabase } from "drizzle-orm/postgres-js";
import * as schema from "../db/schema";
import { ledgerFloorTextSql } from "../db/ledger-floor";
import type { LedgerContext } from "../ledger";
import type { TenantContext } from "./tenant-context";

type Db = PostgresJsDatabase<typeof schema>;
/** Transaction handle on which the RLS settings of `withTenant` are active. */
export type TenantTx = Parameters<Parameters<Db["transaction"]>[0]>[0];

/** The transaction as services see it: opaque, no members. Only `dbOf` gets the queryable handle behind it. */
export class Tx {
  declare private readonly nominal: true;
}

const handles = new WeakMap<Tx, TenantTx>();

/** Runs `fn` with the opaque handle of `tx`; the handle stops working when `fn` ends (`dbOf` throws on it). */
async function withHandle<T>(
  tx: TenantTx,
  fn: (handle: Tx) => Promise<T>,
): Promise<T> {
  const handle = new Tx();
  handles.set(handle, tx);
  try {
    return await fn(handle);
  } finally {
    handles.delete(handle);
  }
}

/** The queryable transaction behind a `Tx`. For repos and the data layer only (an ESLint rule enforces it). */
export function dbOf(tx: Tx): TenantTx {
  const db = handles.get(tx);
  if (db === undefined) throw new Error("dbOf: not a transaction handle");
  return db;
}

/** Runs `fn` in a nested transaction (a savepoint) of `tx`, with its own opaque handle. */
export function nestedTransaction<T>(
  tx: Tx,
  fn: (inner: Tx) => Promise<T>,
): Promise<T> {
  return dbOf(tx).transaction((inner) => withHandle(inner, fn));
}

const TX_SNAPSHOT = sql`set transaction isolation level repeatable read read only`;

/** Starts a drizzle query now (they are lazy) so postgres.js pipelines it with what follows. */
function start<T>(query: PromiseLike<T>): Promise<T> {
  return Promise.resolve(query.then((value) => value));
}

/**
 * Runs `fn` after `prelude` queries that were started first on the same connection: postgres.js
 * pipelines them with the first queries of `fn`, so the transaction settings cost no round trip of
 * their own. A failed prelude is reported instead of the errors it causes in `fn`.
 */
async function afterPrelude<T>(
  prelude: Promise<unknown>,
  fn: () => Promise<T>,
): Promise<T> {
  prelude.catch(() => {});
  let result: T;
  try {
    result = await fn();
  } catch (error) {
    await prelude;
    throw error;
  }
  await prelude;
  return result;
}

/** The settings that make RLS apply: one statement, `app.project_id` only when given. */
function tenantSettings(tx: TenantTx, tenantId: string, projectId?: string) {
  return start(
    projectId === undefined
      ? tx.execute(sql`select set_config('app.tenant_id', ${tenantId}, true)`)
      : tx.execute(
          sql`select set_config('app.tenant_id', ${tenantId}, true), set_config('app.project_id', ${projectId}, true)`,
        ),
  );
}

/**
 * The only way to touch tenant tables (project, environment, and every future table with
 * `tenant_id`). Runs `fn` in a transaction where `app.tenant_id` (and `app.project_id`
 * when given) are set, so the row-level security policies apply. Settings are
 * transaction-local: they cannot leak to another request on the same pooled connection.
 * Never use `useDb()` directly for tenant tables. The settings are sent pipelined with the first
 * queries of `fn` (same connection, same order), not as a round trip of their own.
 */
export function withTenant<T>(
  ctx: Pick<TenantContext, "tenantId">,
  fn: (tx: Tx) => Promise<T>,
  options: {
    projectId?: string;
    /** Run as a read-only REPEATABLE READ transaction: one consistent snapshot for many reads. */
    snapshot?: boolean;
  } = {},
): Promise<T> {
  if (ctx.tenantId === "") throw new Error("withTenant: empty tenantId");
  if (options.projectId === "") throw new Error("withTenant: empty projectId");
  return useDb().transaction(async (tx) => {
    const prelude = Promise.all([
      options.snapshot ? start(tx.execute(TX_SNAPSHOT)) : undefined,
      tenantSettings(tx, ctx.tenantId, options.projectId),
    ]);
    return afterPrelude(prelude, () => withHandle(tx, fn));
  });
}

/**
 * ONLY for one multi-tenant unit of work (the account delete): one transaction with no tenant set
 * at the start, where `enter(tenantId)` sets `app.tenant_id` (same setting as `withTenant`) for the
 * statements that follow. Everything else uses `withTenant`.
 */
export function withTenantSwitch<T>(
  fn: (uow: Tx, enter: (tenantId: string) => Promise<void>) => Promise<T>,
): Promise<T> {
  return useDb().transaction((tx) =>
    withHandle(tx, (handle) =>
      fn(handle, async (tenantId) => {
        if (tenantId === "")
          throw new Error("withTenantSwitch: empty tenantId");
        await tenantSettings(tx, tenantId);
      }),
    ),
  );
}

/** Sets `app.project_id` for the RLS of the ledger tables and `span_text` (transaction-local). */
export function inProject(tx: TenantTx, projectId: string) {
  return tx.execute(
    sql`select set_config('app.project_id', ${projectId}, true)`,
  );
}

/**
 * `withTenant` for a read of one environment of the caller's tenant: in one transaction it finds
 * the environment's project (404 when the tenant has no such environment), sets `app.project_id`
 * to it and runs `fn`. Replaces `requireEnvironmentProject` + `withTenant`, which used two
 * transactions. A caller limited to one project (`ctx.projectId`, a service key) gets a 404 for
 * an environment of any other project, the same as for one that does not exist.
 */
export function withEnvironment<T>(
  ctx: Pick<TenantContext, "tenantId" | "projectId">,
  environmentId: string,
  fn: (tx: Tx, chain: LedgerContext) => Promise<T>,
  options: { snapshot?: boolean } = {},
): Promise<T> {
  if (ctx.tenantId === "") throw new Error("withTenant: empty tenantId");
  return useDb().transaction(async (tx) => {
    const prelude = Promise.all([
      options.snapshot ? start(tx.execute(TX_SNAPSHOT)) : undefined,
      tenantSettings(tx, ctx.tenantId),
    ]);
    // The lookup is queued behind the settings; if they fail, their error is the one reported.
    const [env] = await afterPrelude(prelude, () =>
      start(
        tx
          .select({
            projectId: schema.environment.projectId,
            set: sql<string>`set_config('app.project_id', ${schema.environment.projectId}, true)`,
            floor: ledgerFloorTextSql(schema.environment.ledgerRetentionDays),
          })
          .from(schema.environment)
          .where(
            and(
              eq(schema.environment.tenantId, ctx.tenantId),
              eq(schema.environment.id, environmentId),
              ctx.projectId === undefined
                ? undefined
                : eq(schema.environment.projectId, ctx.projectId),
            ),
          ),
      ),
    );
    if (!env) {
      throw notFound("Environment not found");
    }
    return withHandle(tx, (handle) =>
      fn(handle, {
        tenantId: ctx.tenantId,
        projectId: env.projectId,
        environmentId,
        ...(env.floor === null ? {} : { floor: env.floor }),
      }),
    );
  });
}

/**
 * 404 unless `projectId` is a live project of the caller's tenant, checked on `tx`. With
 * `lock: true` the row is also locked `FOR SHARE` until the end of the transaction: a concurrent
 * soft delete of the project (`ctxflow_mark_deleted`) then waits for it, or, when it came first,
 * the row is re-checked after the wait, found hidden and the call is a 404. Use it before
 * inserting a child that the delete would otherwise miss (the foreign key check skips RLS).
 */
export async function assertProjectInTenant(
  tx: TenantTx,
  tenantId: string,
  projectId: string,
  options: { lock?: boolean } = {},
): Promise<void> {
  const query = tx
    .select({ id: schema.project.id })
    .from(schema.project)
    .where(
      and(
        eq(schema.project.tenantId, tenantId),
        eq(schema.project.id, projectId),
      ),
    );
  const [parent] = options.lock ? await query.for("share") : await query;
  if (!parent) {
    throw notFound("Project not found");
  }
}
