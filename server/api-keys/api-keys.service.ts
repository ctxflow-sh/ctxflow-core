import { environmentKindOf } from "#shared/environment-status";
import { whoamiResponseSchema, type WhoamiResponse } from "#shared/whoami";
import { notFound, conflict } from "../errors";
import * as environmentRepo from "../environments/environments.repo";
import { withEnvironment, withTenant, type Tx } from "../utils/tenant";
import { actorUserId, type TenantContext } from "../utils/tenant-context";
import * as repo from "./api-keys.repo";
import {
  bearerSecret,
  generateApiKey,
  hashApiKey,
  isWellFormedSecret,
  prefixOf,
  type ApiKeyContext,
} from "./api-keys.rules";

export type { ApiKeyContext } from "./api-keys.rules";
export type { ApiKeyRow } from "./api-keys.repo";

/** A new key as stored, with its secret: the only time the secret exists outside the caller. */
export interface CreatedKey {
  row: repo.ApiKeyRow;
  secret: string;
}

/** The keys of an environment of the project, newest first; 404 when the environment is another project's. */
export function listApiKeys(
  ctx: TenantContext,
  projectId: string,
  environmentId: string,
): Promise<repo.ApiKeyRow[]> {
  return withEnvironment(ctx, environmentId, (uow, chain) => {
    // A live environment of another project is a 404 too.
    if (chain.projectId !== projectId) {
      throw notFound("Environment not found");
    }
    return repo.list(uow, {
      tenantId: ctx.tenantId,
      projectId,
      environmentId,
    });
  });
}

/** Inserts a key with a fresh secret in the caller's transaction. */
async function insertKey(
  uow: Tx,
  scope: repo.KeyScope,
  name: string,
  createdBy: string | null,
): Promise<CreatedKey> {
  const { secret, prefix, hash } = generateApiKey();
  const row = await repo.insert(uow, {
    ...scope,
    name,
    createdBy,
    prefix,
    hash,
  });
  return { row, secret };
}

/** Creates a key for an environment of the project; 404 when there is none. */
export function createApiKey(
  ctx: TenantContext,
  input: { projectId: string; environmentId: string; name: string },
): Promise<CreatedKey> {
  const { projectId, environmentId, name } = input;
  return withTenant(
    ctx,
    async (uow) => {
      const found = await environmentRepo.findId(uow, {
        tenantId: ctx.tenantId,
        projectId,
        environmentId,
      });
      if (!found) throw notFound("Environment not found");
      return insertKey(
        uow,
        { tenantId: ctx.tenantId, projectId, environmentId },
        name,
        actorUserId(ctx),
      );
    },
    { projectId },
  );
}

/** Deletes a key that was never handed out, only to compensate a failed creation (no endpoint); no error when it is gone. */
export async function deleteApiKey(
  ctx: TenantContext,
  input: { projectId: string; environmentId: string; keyId: string },
): Promise<void> {
  const { projectId, environmentId, keyId } = input;
  await withTenant(
    ctx,
    (uow) =>
      repo.remove(
        uow,
        { tenantId: ctx.tenantId, projectId, environmentId },
        keyId,
      ),
    { projectId },
  );
}

/** Revokes an active key; 404 when there is none. */
export async function revokeApiKey(
  ctx: TenantContext,
  input: { projectId: string; environmentId: string; keyId: string },
): Promise<repo.ApiKeyRow> {
  const { projectId, environmentId, keyId } = input;
  const revoked = await withTenant(
    ctx,
    (uow) =>
      repo.revoke(
        uow,
        { tenantId: ctx.tenantId, projectId, environmentId },
        keyId,
      ),
    { projectId },
  );
  if (!revoked) throw notFound("Active API key not found");
  return revoked;
}

/** Creates a key that replaces `keyId`; the old key is locked, and must be neither revoked nor replaced. */
export function rotateApiKey(
  ctx: TenantContext,
  input: {
    projectId: string;
    environmentId: string;
    keyId: string;
    name: string;
  },
): Promise<CreatedKey> {
  const { projectId, environmentId, keyId, name } = input;
  const scope = { tenantId: ctx.tenantId, projectId, environmentId };
  return withTenant(
    ctx,
    async (uow) => {
      const old = await repo.lockForRotation(uow, scope, keyId);
      if (!old) throw notFound("API key not found");
      if (old.revokedAt !== null || old.replacedById !== null) {
        throw conflict("API key already revoked or replaced");
      }
      const created = await insertKey(uow, scope, name, actorUserId(ctx));
      await repo.linkReplacement(uow, scope, keyId, created.row.id);
      return created;
    },
    { projectId },
  );
}

/**
 * Resolves an `Authorization: Bearer <key>` header value to its tenant, project and environment,
 * or null when absent, malformed, unknown or revoked. It does not touch `last_used_at`: callers
 * use {@link touchApiKey}.
 */
export async function resolveBearerKey(
  authorization: string | undefined,
): Promise<ApiKeyContext | null> {
  const secret = bearerSecret(authorization);
  if (secret === undefined || !isWellFormedSecret(secret)) return null;
  return repo.resolveByHash(hashApiKey(secret));
}

/** Prefixes whose rejection was sent to the database lately, with the time (ms). */
const recentRejections = new Map<string, number>();
const REJECTION_TTL_MS = 60_000;
const REJECTION_CACHE_MAX = 1000;

/**
 * Records that ingestion rejected `authorization` (401), when the request can be attributed to a
 * key: the secret of a revoked key, or a prefix that names exactly one key with a wrong secret.
 * The write only updates existing rows, at most once a minute per key, so an unauthenticated
 * caller cannot create or flood anything. A malformed token and an unknown key never reach the
 * database, and a key already sent in the last minute (in this process) is skipped. Callers do
 * not await it and log a failure.
 */
export async function recordApiKeyRejection(
  authorization: string | undefined,
  nowMs: number = Date.now(),
): Promise<void> {
  const secret = bearerSecret(authorization);
  if (secret === undefined || !isWellFormedSecret(secret)) return;
  const prefix = prefixOf(secret);
  const sentAt = recentRejections.get(prefix);
  if (sentAt !== undefined && nowMs - sentAt < REJECTION_TTL_MS) return;
  if (recentRejections.size >= REJECTION_CACHE_MAX) {
    for (const [key, at] of recentRejections) {
      if (nowMs - at >= REJECTION_TTL_MS) recentRejections.delete(key);
    }
    // Still full: drop the oldest entry (insertion order) so memory stays bounded.
    const oldest = recentRejections.keys().next().value;
    if (recentRejections.size >= REJECTION_CACHE_MAX && oldest !== undefined)
      recentRejections.delete(oldest);
  }
  recentRejections.set(prefix, nowMs);
  await repo.recordRejection(hashApiKey(secret), prefix);
}

/** Sets `last_used_at` of the key, at most once per minute, but at once after a rejection (so a recovered key clears its "Rejected" chip). Callers treat a failure as best effort. */
export async function touchApiKey(key: ApiKeyContext): Promise<void> {
  await withTenant(
    { tenantId: key.tenantId },
    (uow) => repo.touch(uow, key.keyId),
    { projectId: key.projectId },
  );
}

/** Project name, environment name and kind, and the time of the newest event of the key's environment. */
export function readWhoami(key: ApiKeyContext): Promise<WhoamiResponse> {
  return withTenant(
    { tenantId: key.tenantId },
    async (uow) => {
      const { env, lastEventAt } = await repo.readKeyTarget(uow, key);
      if (env === undefined) throw new Error("whoami: key without environment");
      return whoamiResponseSchema.parse({
        project: { name: env.project },
        environment: {
          name: env.environment,
          kind: environmentKindOf(env.slug),
        },
        lastEventAt: lastEventAt?.toISOString() ?? null,
      });
    },
    { projectId: key.projectId },
  );
}
