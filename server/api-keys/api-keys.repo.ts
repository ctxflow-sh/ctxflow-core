import { and, desc, eq, isNull, sql } from "drizzle-orm";
import { z } from "zod";
import { apiKey, environment, evidenceEvent, project } from "../db/schema";
import { useDb } from "../utils/db";
import { dbOf, type Tx } from "../utils/tenant";
import type { ApiKeyContext } from "./api-keys.rules";

/** Columns of `api_key` that make a key summary; never the hash. */
export const apiKeySummaryColumns = {
  id: apiKey.id,
  name: apiKey.name,
  prefix: apiKey.prefix,
  createdAt: apiKey.createdAt,
  lastUsedAt: apiKey.lastUsedAt,
  revokedAt: apiKey.revokedAt,
  lastRejectedAt: apiKey.lastRejectedAt,
  lastRejectionReason: apiKey.lastRejectionReason,
  replacedById: apiKey.replacedById,
};

/** A key row as the summary columns read it (never the hash). */
export type ApiKeyRow = Pick<
  typeof apiKey.$inferSelect,
  | "id"
  | "name"
  | "prefix"
  | "createdAt"
  | "lastUsedAt"
  | "revokedAt"
  | "lastRejectedAt"
  | "lastRejectionReason"
  | "replacedById"
>;

/** The environment a key belongs to: every query of a key is narrowed by all three ids. */
export interface KeyScope {
  tenantId: string;
  projectId: string;
  environmentId: string;
}

const scopeOf = (scope: KeyScope) =>
  and(
    eq(apiKey.tenantId, scope.tenantId),
    eq(apiKey.projectId, scope.projectId),
    eq(apiKey.environmentId, scope.environmentId),
  );

const resolvedRow = z.object({
  key_id: z.string(),
  tenant_id: z.string(),
  project_id: z.string(),
  environment_id: z.string(),
});

/**
 * Resolves a stored hash to its tenant, project and environment, or null when it is unknown or
 * revoked. Runs before the tenant is known (ingestion), so it calls the SECURITY DEFINER function
 * `ctxflow_resolve_api_key` through the app connection instead of querying `api_key` (RLS would
 * hide every row). The lookup is a unique index match on the SHA-256 hash.
 */
export async function resolveByHash(
  hash: string,
): Promise<ApiKeyContext | null> {
  const rows = await useDb().execute(
    sql`select key_id, tenant_id, project_id, environment_id from ctxflow_resolve_api_key(${hash})`,
  );
  const [row] = rows;
  if (row === undefined) return null;
  const parsed = resolvedRow.parse(row);
  return {
    keyId: parsed.key_id,
    tenantId: parsed.tenant_id,
    projectId: parsed.project_id,
    environmentId: parsed.environment_id,
  };
}

/**
 * Records a rejection through the SECURITY DEFINER function `ctxflow_record_api_key_rejection`: it
 * only updates existing rows, at most once a minute per key.
 */
export async function recordRejection(
  hash: string,
  prefix: string,
): Promise<void> {
  await useDb().execute(
    sql`select ctxflow_record_api_key_rejection(${hash}, ${prefix})`,
  );
}

/** Sets `last_used_at` of a key, at most once per minute, but at once after a rejection. */
export async function touch(uow: Tx, keyId: string): Promise<void> {
  await dbOf(uow).execute(
    sql`update api_key set last_used_at = now()
          where id = ${keyId} and (
            last_used_at is null or last_used_at < now() - interval '1 minute'
            or last_rejected_at > last_used_at)`,
  );
}

/** The keys of an environment, newest first. */
export function list(uow: Tx, scope: KeyScope): Promise<ApiKeyRow[]> {
  return dbOf(uow)
    .select(apiKeySummaryColumns)
    .from(apiKey)
    .where(scopeOf(scope))
    .orderBy(desc(apiKey.createdAt));
}

/** Inserts a key (only its hash is stored) and returns its row. */
export async function insert(
  uow: Tx,
  key: KeyScope & {
    name: string;
    /** The user who created it; null for a service key (the column references `user`). */
    createdBy: string | null;
    prefix: string;
    hash: string;
  },
): Promise<ApiKeyRow> {
  const [created] = await dbOf(uow)
    .insert(apiKey)
    .values({ id: crypto.randomUUID(), ...key })
    .returning(apiKeySummaryColumns);
  if (!created) throw new Error("api_key insert returned no row");
  return created;
}

/** Deletes a key that was never handed out, only to compensate a failed creation (no endpoint); false when there is none. */
export async function remove(
  uow: Tx,
  scope: KeyScope,
  keyId: string,
): Promise<boolean> {
  const deleted = await dbOf(uow)
    .delete(apiKey)
    .where(and(scopeOf(scope), eq(apiKey.id, keyId)))
    .returning({ id: apiKey.id });
  return deleted.length > 0;
}

/**
 * Revokes an active key and un-links the live keys that it replaced. Returns the revoked row, or
 * undefined when there is no active key with that id in the environment.
 */
export async function revoke(
  uow: Tx,
  scope: KeyScope,
  keyId: string,
): Promise<ApiKeyRow | undefined> {
  const tx = dbOf(uow);
  const rows = await tx
    .update(apiKey)
    .set({ revokedAt: sql`now()` })
    .where(and(scopeOf(scope), eq(apiKey.id, keyId), isNull(apiKey.revokedAt)))
    .returning(apiKeySummaryColumns);
  if (rows.length > 0)
    await tx
      .update(apiKey)
      .set({ replacedById: null })
      .where(
        and(
          scopeOf(scope),
          eq(apiKey.replacedById, keyId),
          isNull(apiKey.revokedAt),
        ),
      );
  return rows[0];
}

/** Locks a key `FOR UPDATE` (two rotations at once cannot both link it) and reads its state. */
export async function lockForRotation(
  uow: Tx,
  scope: KeyScope,
  keyId: string,
): Promise<
  { revokedAt: Date | null; replacedById: string | null } | undefined
> {
  const [old] = await dbOf(uow)
    .select({ revokedAt: apiKey.revokedAt, replacedById: apiKey.replacedById })
    .from(apiKey)
    .where(and(scopeOf(scope), eq(apiKey.id, keyId)))
    .for("update");
  return old;
}

/** Links an unreplaced key to its replacement. */
export async function linkReplacement(
  uow: Tx,
  scope: KeyScope,
  keyId: string,
  replacedById: string,
): Promise<void> {
  await dbOf(uow)
    .update(apiKey)
    .set({ replacedById })
    .where(
      and(scopeOf(scope), eq(apiKey.id, keyId), isNull(apiKey.replacedById)),
    );
}

/**
 * Project name, environment name and slug of the key's environment, and the time of the newest
 * event of the chain: the last row of the chain's unique `(tenant, project, environment, seq)`
 * index, one index lookup whatever the size of the ledger.
 */
export async function readKeyTarget(
  uow: Tx,
  key: ApiKeyContext,
): Promise<{
  env: { project: string; environment: string; slug: string } | undefined;
  lastEventAt: Date | undefined;
}> {
  const tx = dbOf(uow);
  const [[env], [last]] = await Promise.all([
    tx
      .select({
        project: project.name,
        environment: environment.name,
        slug: environment.slug,
      })
      .from(environment)
      .innerJoin(
        project,
        and(
          eq(project.tenantId, environment.tenantId),
          eq(project.id, environment.projectId),
        ),
      )
      .where(
        and(
          eq(environment.tenantId, key.tenantId),
          eq(environment.projectId, key.projectId),
          eq(environment.id, key.environmentId),
        ),
      ),
    tx
      .select({ receivedAt: evidenceEvent.receivedAt })
      .from(evidenceEvent)
      .where(
        and(
          eq(evidenceEvent.tenantId, key.tenantId),
          eq(evidenceEvent.projectId, key.projectId),
          eq(evidenceEvent.environmentId, key.environmentId),
        ),
      )
      .orderBy(desc(evidenceEvent.seq))
      .limit(1),
  ]);
  return { env, lastEventAt: last?.receivedAt };
}
