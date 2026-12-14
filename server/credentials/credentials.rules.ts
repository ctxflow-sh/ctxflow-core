import { z } from "zod";
import type { OrgRole } from "#shared/access";
import {
  PERSONAL_TOKEN_MAX_DAYS,
  SERVICE_KEY_DEFAULT_MAX_DAYS,
  SERVICE_KEY_MAX_DAYS_LIMIT,
  SERVICE_KEY_ROLES,
  type CredentialKind,
  type PersonalTokenSummary,
  type ServiceKeyRole,
  type ServiceKeySummary,
} from "#shared/credentials";
import { forbidden, validation } from "../errors";

/** Roles in ascending privilege order. */
const ROLE_RANK: Record<OrgRole, number> = {
  viewer: 0,
  member: 1,
  admin: 2,
  owner: 3,
};

/** 403 when a key would carry a role above the creator's: nobody hands out more than they hold. */
export function assertRoleCeiling(
  creator: OrgRole,
  requested: ServiceKeyRole,
): void {
  if (ROLE_RANK[requested] > ROLE_RANK[creator]) {
    throw forbidden(
      `A key cannot have a role above yours (${creator}); asked for ${requested}`,
    );
  }
}

/**
 * The instance maximum life of a service key, in days, from `CTXFLOW_SERVICE_KEY_MAX_DAYS`;
 * `SERVICE_KEY_DEFAULT_MAX_DAYS` when unset or empty. Throws on any other value that is not an
 * integer from 1 to `SERVICE_KEY_MAX_DAYS_LIMIT`: a policy that is mistyped must not silently
 * become a different maximum.
 */
export function parseServiceKeyMaxDays(raw: string | undefined): number {
  const text = raw?.trim() ?? "";
  if (text === "") return SERVICE_KEY_DEFAULT_MAX_DAYS;
  const days = Number(text);
  if (
    !Number.isInteger(days) ||
    days < 1 ||
    days > SERVICE_KEY_MAX_DAYS_LIMIT
  ) {
    throw new Error(
      `CTXFLOW_SERVICE_KEY_MAX_DAYS must be a whole number of days from 1 to ${SERVICE_KEY_MAX_DAYS_LIMIT}, or empty for the default of ${SERVICE_KEY_DEFAULT_MAX_DAYS} (got "${text}")`,
    );
  }
  return days;
}

/**
 * The days a credential lives; no credential is without expiry. A personal token must expire in
 * 1..365 days; a service key in 1..`maxServiceDays`, and when it omits the expiry it gets
 * `maxServiceDays`. Throws a validation error naming `expiresInDays`.
 */
export function resolveExpiryDays(
  kind: CredentialKind,
  requested: number | undefined,
  maxServiceDays: number,
): number {
  const max = kind === "personal" ? PERSONAL_TOKEN_MAX_DAYS : maxServiceDays;
  const refuse = (message: string) =>
    validation([{ path: ["expiresInDays"], message }]);
  if (requested === undefined) {
    if (kind === "personal") throw refuse("An expiry is required");
    return max;
  }
  if (!Number.isInteger(requested) || requested < 1) {
    throw refuse("The expiry must be a whole number of days, at least 1");
  }
  if (requested > max) {
    throw refuse(`The expiry cannot exceed ${max} days`);
  }
  return requested;
}

const serviceMetadataSchema = z.object({
  role: z.enum(SERVICE_KEY_ROLES),
  projectId: z.string().min(1).optional(),
  createdBy: z.string().min(1).optional(),
});
const personalMetadataSchema = z.object({ organizationId: z.string().min(1) });

/** Metadata of a service key as stored. */
export type ServiceKeyMetadata = z.infer<typeof serviceMetadataSchema>;
/** Metadata of a personal token as stored. */
export type PersonalTokenMetadata = z.infer<typeof personalMetadataSchema>;

/** A stored credential as the repo reads it (never the hash). */
export interface CredentialRow {
  id: string;
  name: string | null;
  start: string | null;
  referenceId: string;
  enabled: boolean;
  expiresAt: Date | null;
  lastRequest: Date | null;
  createdAt: Date;
  updatedAt: Date;
  /** JSON text. */
  metadata: string | null;
}

/** The metadata of a service key as the plugin returns it, or null when it is not what we store. */
export function parseServiceMetadata(raw: unknown): ServiceKeyMetadata | null {
  const parsed = serviceMetadataSchema.safeParse(raw);
  return parsed.success ? parsed.data : null;
}

/** The metadata of a personal token as the plugin returns it, or null when it is not what we store. */
export function parsePersonalMetadata(
  raw: unknown,
): PersonalTokenMetadata | null {
  const parsed = personalMetadataSchema.safeParse(raw);
  return parsed.success ? parsed.data : null;
}

/** The plugin stores metadata as JSON text; a legacy row may hold it stringified twice. */
function parseStoredJson(value: string | null): unknown {
  if (value === null) return null;
  const parsed: unknown = JSON.parse(value);
  return typeof parsed === "string" ? JSON.parse(parsed) : parsed;
}

const iso = (date: Date | null) => (date === null ? null : date.toISOString());

function commonFields(row: CredentialRow) {
  return {
    id: row.id,
    name: row.name ?? "",
    start: row.start,
    createdAt: row.createdAt.toISOString(),
    expiresAt: iso(row.expiresAt),
    lastUsedAt: iso(row.lastRequest),
    // A revoked key is disabled and never touched again, so its last update is the revocation.
    revokedAt: row.enabled ? null : row.updatedAt.toISOString(),
  };
}

/** The wire summary of a service key row. */
export function toServiceKeySummary(row: CredentialRow): ServiceKeySummary {
  const metadata = serviceMetadataSchema.parse(parseStoredJson(row.metadata));
  return {
    ...commonFields(row),
    role: metadata.role,
    projectId: metadata.projectId ?? null,
    createdBy: metadata.createdBy ?? null,
  };
}

/** The wire summary of a personal token row. */
export function toPersonalTokenSummary(
  row: CredentialRow,
): PersonalTokenSummary {
  const metadata = personalMetadataSchema.parse(parseStoredJson(row.metadata));
  return { ...commonFields(row), organizationId: metadata.organizationId };
}

/** Whole seconds from `nowMs` to the end of the fixed window (of `windowSeconds`) it falls in; at least 1. */
export function secondsToWindowEnd(
  nowMs: number,
  windowSeconds: number,
): number {
  const windowMs = windowSeconds * 1000;
  return Math.max(1, Math.ceil((windowMs - (nowMs % windowMs)) / 1000));
}
