import { createHash, randomBytes } from "node:crypto";
import { sql } from "drizzle-orm";
import { z } from "zod";
import { apiKey } from "../db/schema";
import {
  API_KEY_REJECTION_REASONS,
  type ApiKeyRejectionReason,
  type ApiKeySummary,
} from "#shared/tenancy";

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
export function hashApiKey(secret: string): string {
  return createHash("sha256").update(secret).digest("hex");
}

/** New secret and its stored parts. The secret is never persisted. */
export function generateApiKey(): {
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
  };
}

/** The stored reason when it is a known one (a CHECK constraint keeps the column to them). */
function rejectionReason(value: string | null): ApiKeyRejectionReason | null {
  return API_KEY_REJECTION_REASONS.find((r) => r === value) ?? null;
}

/** Resolves an `Authorization: Bearer <key>` header value, or null when absent or invalid. */
export async function resolveBearerKey(
  authorization: string | undefined,
): Promise<ApiKeyContext | null> {
  const secret = /^Bearer +(\S+)$/i.exec(authorization ?? "")?.[1];
  return secret === undefined ? null : resolveApiKey(secret);
}

/** `ctx_` plus 8 hex: the visible part of a key, which attributes a request whose secret is wrong. */
const PREFIX_RE = /^ctx_[0-9a-f]{8}/;

/**
 * Records that ingestion rejected `authorization` (401), when the request can be attributed to a
 * key: the secret of a revoked key, or a known prefix with a wrong secret. The write is the
 * SECURITY DEFINER function `ctxflow_record_api_key_rejection`: it only updates existing rows, at
 * most once a minute per key, so an unauthenticated caller cannot create or flood anything. An
 * unknown key leaves no trace. Best effort: the caller ignores a failure.
 */
export async function recordApiKeyRejection(
  authorization: string | undefined,
): Promise<void> {
  const secret = /^Bearer +(\S+)$/i.exec(authorization ?? "")?.[1];
  const prefix = secret === undefined ? undefined : PREFIX_RE.exec(secret)?.[0];
  if (secret === undefined || prefix === undefined) return;
  await useDb().execute(
    sql`select ctxflow_record_api_key_rejection(${hashApiKey(secret)}, ${prefix})`,
  );
}

/** Sets `last_used_at` of the key, at most once per minute. Callers treat a failure as best effort. */
export async function touchApiKey(key: ApiKeyContext): Promise<void> {
  await withTenant(
    { tenantId: key.tenantId },
    async (tx) => {
      await tx.execute(
        sql`update api_key set last_used_at = now()
          where id = ${key.keyId} and (last_used_at is null or last_used_at < now() - interval '1 minute')`,
      );
    },
    { projectId: key.projectId },
  );
}
