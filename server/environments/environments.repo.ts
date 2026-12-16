import { and, asc, eq, isNull, sql, type SQL } from "drizzle-orm";
import type { OrgRole } from "#shared/access";
import type { EnvironmentStatus } from "#shared/environment-status";
import type { SignalSeen } from "#shared/signal-capabilities";
import type { ApiKeySummary } from "#shared/tenancy";
import { signalRows } from "../analytics/metrics.repo";
import { turnRefsOfTrace } from "../analytics/refs.repo";
import type { LedgerContext } from "../ledger";
import { toApiKeySummary } from "../api-keys/api-keys.rules";
import { apiKeySummaryColumns } from "../api-keys/api-keys.repo";
import { apiKey, environment } from "../db/schema";
import { conflict } from "../errors";
import { mergeStored, type IgnoredTally } from "../ingest/ignored";
import { deleteImpact as readDeleteImpact } from "../purge/purge.repo";
import { isUniqueViolation } from "../utils/db-errors";
import { useDb } from "../utils/db";
import {
  assertProjectInTenant,
  dbOf,
  type TenantTx,
  type Tx,
} from "../utils/tenant";
import { statusOfEnvironment } from "./environments.rules";

/** The stored environment row. */
export type EnvironmentRow = typeof environment.$inferSelect;

/** One environment of a tenant's project. */
export interface EnvironmentScope {
  tenantId: string;
  projectId: string;
  environmentId: string;
}

const scopeOf = (scope: EnvironmentScope) =>
  and(
    eq(environment.tenantId, scope.tenantId),
    eq(environment.projectId, scope.projectId),
    eq(environment.id, scope.environmentId),
  );

/** 404 unless the project is a live project of the tenant; `lock` takes it `FOR SHARE` (see `assertProjectInTenant`). */
export function assertProjectLive(
  uow: Tx,
  tenantId: string,
  projectId: string,
  options: { lock?: boolean } = {},
): Promise<void> {
  return assertProjectInTenant(dbOf(uow), tenantId, projectId, options);
}

/** Inserts an environment; an environment name in use in the project is a conflict. */
export async function insert(
  uow: Tx,
  values: {
    tenantId: string;
    projectId: string;
    name: string;
    slug: string;
    ledgerRetentionDays: number | null;
  },
): Promise<EnvironmentRow> {
  try {
    const [row] = await dbOf(uow)
      .insert(environment)
      .values({ id: crypto.randomUUID(), ...values })
      .returning();
    if (!row) throw new Error("environment insert returned no row");
    return row;
  } catch (error) {
    if (isUniqueViolation(error)) {
      throw conflict("An environment with this name already exists");
    }
    throw error;
  }
}

/** Renames an environment; undefined when the project has none with that id. */
export async function rename(
  uow: Tx,
  scope: EnvironmentScope,
  name: string,
): Promise<EnvironmentRow | undefined> {
  const [updated] = await dbOf(uow)
    .update(environment)
    .set({ name })
    .where(scopeOf(scope))
    .returning();
  return updated;
}

/** The id of the environment, or undefined when the project has none with that id. */
export async function findId(
  uow: Tx,
  scope: EnvironmentScope,
): Promise<string | undefined> {
  const [found] = await dbOf(uow)
    .select({ id: environment.id })
    .from(environment)
    .where(scopeOf(scope));
  return found?.id;
}

/** The id of the live environment of the project with this slug (`dev`), or undefined. */
export async function findLiveIdBySlug(
  uow: Tx,
  scope: { tenantId: string; projectId: string },
  slug: string,
): Promise<string | undefined> {
  const [found] = await dbOf(uow)
    .select({ id: environment.id })
    .from(environment)
    .where(
      and(
        eq(environment.tenantId, scope.tenantId),
        eq(environment.projectId, scope.projectId),
        eq(environment.slug, slug),
        isNull(environment.deletedAt),
      ),
    );
  return found?.id;
}

/** The settings of an environment; undefined when there is none. */
export async function readSettings(
  uow: Tx,
  scope: EnvironmentScope,
): Promise<{ ledgerRetentionDays: number | null } | undefined> {
  const [found] = await dbOf(uow)
    .select({ ledgerRetentionDays: environment.ledgerRetentionDays })
    .from(environment)
    .where(scopeOf(scope));
  return found;
}

/** Applies a settings patch; returns the settings, or undefined when there is no such environment. */
export async function updateSettings(
  uow: Tx,
  scope: EnvironmentScope,
  patch: { ledgerRetentionDays?: number | null },
): Promise<{ ledgerRetentionDays: number | null } | undefined> {
  const [updated] = await dbOf(uow)
    .update(environment)
    .set(patch)
    .where(scopeOf(scope))
    .returning({ ledgerRetentionDays: environment.ledgerRetentionDays });
  return updated;
}

/** What deleting the environment would remove (read-only; see `purge/impact`). */
export function deleteImpact(uow: Tx, scope: EnvironmentScope) {
  return readDeleteImpact(uow, "environment", scope);
}

/** An environment with its ingest status. */
export interface EnvironmentStatusRow {
  id: string;
  projectId: string;
  name: string;
  slug: string;
  createdAt: Date;
  status: EnvironmentStatus;
}

/** Signals seen and keys of every environment of a project, grouped by environment id. */
interface ProjectIngestRows {
  signals: Map<string, SignalSeen[]>;
  keys: Map<string, ApiKeySummary[]>;
}

function push<T>(map: Map<string, T[]>, id: string, item: T): void {
  const list = map.get(id);
  if (list === undefined) map.set(id, [item]);
  else list.push(item);
}

/**
 * Signals and keys of the project's environments (`environmentId` narrows to one). The signals are
 * the read-time probes of `span` (`signalRows`), one set per environment; the keys are one query.
 */
async function readIngestRows(
  tx: TenantTx,
  tenantId: string,
  projectId: string,
  environmentIds: readonly string[],
  environmentId?: string,
): Promise<ProjectIngestRows> {
  const [signalSets, keyRows] = await Promise.all([
    Promise.all(
      environmentIds.map(
        async (id) =>
          [
            id,
            await signalRows(tx, { tenantId, projectId, environmentId: id }),
          ] as const,
      ),
    ),
    tx
      .select({
        environmentId: apiKey.environmentId,
        ...apiKeySummaryColumns,
      })
      .from(apiKey)
      .where(
        and(
          eq(apiKey.tenantId, tenantId),
          eq(apiKey.projectId, projectId),
          environmentId === undefined
            ? undefined
            : eq(apiKey.environmentId, environmentId),
        ),
      ),
  ]);
  const signals = new Map<string, SignalSeen[]>(signalSets);
  const keys = new Map<string, ApiKeySummary[]>();
  for (const { environmentId: id, ...row } of keyRows)
    push(keys, id, toApiKeySummary(row));
  return { signals, keys };
}

/**
 * Ingest status of every environment of a project (`only` narrows to one): the signals and keys
 * come from two queries for the whole project, not two per environment. No permission check:
 * callers hold `environment:read`. Takes the queryable transaction for the readers that already
 * have it; use {@link listStatuses} with an opaque `Tx`.
 */
export async function readEnvironmentStatuses(
  tx: TenantTx,
  ctx: { tenantId: string; role: OrgRole },
  projectId: string,
  only?: string,
): Promise<EnvironmentStatusRow[]> {
  const envs = await tx
    .select()
    .from(environment)
    .where(
      and(
        eq(environment.tenantId, ctx.tenantId),
        eq(environment.projectId, projectId),
        only === undefined ? undefined : eq(environment.id, only),
      ),
    )
    .orderBy(asc(environment.createdAt));
  const rows = await readIngestRows(
    tx,
    ctx.tenantId,
    projectId,
    envs.map((e) => e.id),
    only,
  );
  const now = Date.now();
  return envs.map((env) => ({
    id: env.id,
    projectId: env.projectId,
    name: env.name,
    slug: env.slug,
    createdAt: env.createdAt,
    status: statusOfEnvironment(
      env,
      rows.keys.get(env.id) ?? [],
      rows.signals.get(env.id) ?? [],
      ctx.role,
      now,
    ),
  }));
}

/** {@link readEnvironmentStatuses} on an opaque transaction. */
export function listStatuses(
  uow: Tx,
  ctx: { tenantId: string; role: OrgRole },
  projectId: string,
): Promise<EnvironmentStatusRow[]> {
  return readEnvironmentStatuses(dbOf(uow), ctx, projectId);
}

/**
 * Ids of the live environments of a project, as a subquery: `environment_id in ${...}`. Required
 * by reads that span a whole project (RLS hides a deleted `environment` row, not the rows under it).
 */
export function liveEnvironmentIds(tenantId: string, projectId: string): SQL {
  return sql`(select le.id from environment le
    where le.tenant_id = ${tenantId} and le.project_id = ${projectId} and le.deleted_at is null)`;
}

/**
 * Adds `tally` to the stored ignored attributes of the environment: the row is read `FOR UPDATE`
 * and written back merged (bounded as `mergeStored` says), so concurrent writes of several
 * processes queue on the row lock and none is lost.
 */
export async function mergeIgnoredAttributes(
  uow: Tx,
  chain: { tenantId: string; environmentId: string },
  tally: IgnoredTally,
  now: number,
): Promise<void> {
  const tx = dbOf(uow);
  const own = and(
    eq(environment.tenantId, chain.tenantId),
    eq(environment.id, chain.environmentId),
  );
  const [row] = await tx
    .select({ stored: environment.ignoredAttributes })
    .from(environment)
    .where(own)
    .for("update");
  if (row === undefined) return;
  await tx
    .update(environment)
    .set({ ignoredAttributes: mergeStored(row.stored, tally, now) })
    .where(own);
}

/** Age in seconds of the newest ledger event of the whole deployment (`ctxflow_last_ingest`, migration 0037), by the database clock; null when there is none. One primary-key lookup. */
export async function ingestAgeSeconds(): Promise<number | null> {
  const [row] = await useDb().execute<{ age: number | null }>(
    sql`select extract(epoch from (now() - ctxflow_last_ingest()))::float8 as age`,
  );
  return row?.age ?? null;
}

/** The refs of the turns of a trace in the environment, in turn order; empty for an unknown trace. */
export function traceTurnRefs(
  uow: Tx,
  chain: LedgerContext,
  traceId: string,
): Promise<string[]> {
  return turnRefsOfTrace(dbOf(uow), chain, traceId);
}
