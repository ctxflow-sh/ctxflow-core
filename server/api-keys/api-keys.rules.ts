import { createHash, randomBytes } from "node:crypto";
import {
  API_KEY_REJECTION_REASONS,
  type ApiKeyRejectionReason,
  type ApiKeySummary,
} from "#shared/tenancy";

/** Secret format: `ctx_<8 hex>_<43 base64url chars>` (256 bits of randomness). */
const SECRET_RE = /^ctx_[0-9a-f]{8}_[A-Za-z0-9_-]{43}$/;

/** Length of the public prefix of a secret (`ctx_` and 8 hex chars). */
const PREFIX_LENGTH = "ctx_".length + 8;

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

/** True when the secret has the format of a key (checked before any lookup). */
export function isWellFormedSecret(secret: string): boolean {
  return SECRET_RE.test(secret);
}

/** The secret of an `Authorization: Bearer <key>` header value, or undefined when absent. */
export function bearerSecret(
  authorization: string | undefined,
): string | undefined {
  return /^Bearer +(\S+)$/i.exec(authorization ?? "")?.[1];
}

/** The public prefix of a well-formed secret. */
export function prefixOf(secret: string): string {
  return secret.slice(0, PREFIX_LENGTH);
}

/** The stored reason when it is a known one (a CHECK constraint keeps the column to them). */
function rejectionReason(value: string | null): ApiKeyRejectionReason | null {
  return API_KEY_REJECTION_REASONS.find((r) => r === value) ?? null;
}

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
