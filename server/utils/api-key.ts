import { useDb } from "./db";
import { withTenant, dbOf } from "./tenant";
import { createHash, randomBytes } from "node:crypto";
import { sql } from "drizzle-orm";
import { z } from "zod";
import { apiKey } from "../db/schema";
import {
  API_KEY_REJECTION_REASONS,
  type ApiKeyRejectionReason,
  type ApiKeySummary,
  type CreatedApiKey,
} from "#shared/tenancy";
import type { TenantTx } from "./tenant";

/** Secret format: `ctx_<8 hex>_<43 base64url chars>` (256 bits of randomness). */
const SECRET_RE = /^ctx_[0-9a-f]{8}_[A-Za-z0-9_-]{43}$/;

/** Who a key belongs to: everything ingestion needs to open `withTenant`. */
export interface ApiKeyContext {
  keyId: string;
  tenantId: string;
  projectId: string;
  environmentId: string;
}

/** SHA-256 hex of the full secret: the only form in which a key is stored. */
function hashApiKey(secret: string): string {
  return createHash("sha256").update(secret).digest("hex");
}

/** New secret and its stored parts. The secret is never persisted. */
function generateApiKey(): {
  secret: string;
  prefix: string;
  hash: string;
} {
  const prefix = `ctx_${randomBytes(4).toString("hex")}`;
  const secret = `${prefix}_${randomBytes(32).toString("base64url")}`;
  return { secret, prefix, hash: hashApiKey(secret) };
}

const resolvedRow = z.object({
  key_id: z.string(),
  tenant_id: z.string(),
  project_id: z.string(),
  environment_id: z.string(),
});

/**
 * Resolves a presented secret to its tenant, project and environment, or null when the secret
 * is malformed, unknown or revoked. Runs before the tenant is known (ingestion), so it calls the
 * SECURITY DEFINER function `ctxflow_resolve_api_key` through the app connection instead of
 * querying `api_key` (RLS would hide every row). The lookup is a unique index match on the
 * SHA-256 hash, so no constant-time comparison of secrets is needed. It does not touch
 * `last_used_at`: callers update it inside `withTenant`.
 */
async function resolveApiKey(secret: string): Promise<ApiKeyContext | null> {
  if (!SECRET_RE.test(secret)) return null;
  const rows = await useDb().execute(
    sql`select key_id, tenant_id, project_id, environment_id from ctxflow_resolve_api_key(${hashApiKey(secret)})`,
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

/** Columns of `api_key` that make an {@link ApiKeySummary} (see {@link toApiKeySummary}); never the hash. */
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

/** Wire shape of a key row: ISO timestamps, no hash. */
export function toApiKeySummary(row: {
  id: string;
  name: string;
  prefix: string;
  createdAt: Date;
  lastUsedAt: Date | null;
  revokedAt: Date | null;
  lastRejectedAt: Date | null;
  lastRejectionReason: string | null;
  replacedById: string | null;
}): ApiKeySummary {
  return {
    id: row.id,
    name: row.name,
    prefix: row.prefix,
    createdAt: row.createdAt.toISOString(),
    lastUsedAt: row.lastUsedAt?.toISOString() ?? null,
    revokedAt: row.revokedAt?.toISOString() ?? null,
    lastRejectedAt: row.lastRejectedAt?.toISOString() ?? null,
    lastRejectionReason: rejectionReason(row.lastRejectionReason),
    replacedById: row.replacedById,
  };
}

/** The stored reason when it is a known one (a CHECK constraint keeps the column to them). */
function rejectionReason(value: string | null): ApiKeyRejectionReason | null {
  return API_KEY_REJECTION_REASONS.find((r) => r === value) ?? null;
}

/**
 * Inserts a new key for an environment of the tenant and returns it with its secret: the only time
 * the secret exists outside the caller (just its hash is stored). Runs in the caller's transaction.
 */
export async function insertApiKey(
  tx: TenantTx,
  key: {
    tenantId: string;
    projectId: string;
    environmentId: string;
    name: string;
    createdBy: string;
  },
): Promise<CreatedApiKey> {
  const { secret, prefix, hash } = generateApiKey();
  const [created] = await tx
    .insert(apiKey)
    .values({ id: crypto.randomUUID(), ...key, prefix, hash })
    .returning(apiKeySummaryColumns);
  if (!created) throw new Error("api_key insert returned no row");
  return { ...toApiKeySummary(created), secret };
}

/** Resolves an `Authorization: Bearer <key>` header value, or null when absent or invalid. */
export async function resolveBearerKey(
  authorization: string | undefined,
): Promise<ApiKeyContext | null> {
  const secret = /^Bearer +(\S+)$/i.exec(authorization ?? "")?.[1];
  return secret === undefined ? null : resolveApiKey(secret);
}

/** Prefixes whose rejection was sent to the database lately, with the time (ms). */
const recentRejections = new Map<string, number>();
const REJECTION_TTL_MS = 60_000;
const REJECTION_CACHE_MAX = 1000;

/**
 * Records that ingestion rejected `authorization` (401), when the request can be attributed to a
 * key: the secret of a revoked key, or a prefix that names exactly one key with a wrong secret.
 * The write is the SECURITY DEFINER function `ctxflow_record_api_key_rejection`: it only updates
 * existing rows, at most once a minute per key, so an unauthenticated caller cannot create or flood
 * anything. A malformed token and an unknown key never reach the database, and a key already sent
 * in the last minute (in this process) is skipped. Callers do not await it and log a failure.
 */
export async function recordApiKeyRejection(
  authorization: string | undefined,
  nowMs: number = Date.now(),
): Promise<void> {
  const secret = /^Bearer +(\S+)$/i.exec(authorization ?? "")?.[1];
  if (secret === undefined || !SECRET_RE.test(secret)) return;
  const prefix = secret.slice(0, "ctx_".length + 8);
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
  await useDb().execute(
    sql`select ctxflow_record_api_key_rejection(${hashApiKey(secret)}, ${prefix})`,
  );
}

/** Sets `last_used_at` of the key, at most once per minute, but at once after a rejection (so a recovered key clears its "Rejected" chip). Callers treat a failure as best effort. */
export async function touchApiKey(key: ApiKeyContext): Promise<void> {
  await withTenant(
    { tenantId: key.tenantId },
    async (uow) => {
      const tx = dbOf(uow);
      await tx.execute(
        sql`update api_key set last_used_at = now()
          where id = ${key.keyId} and (
            last_used_at is null or last_used_at < now() - interval '1 minute'
            or last_rejected_at > last_used_at)`,
      );
    },
    { projectId: key.projectId },
  );
}
