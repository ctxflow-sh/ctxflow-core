/**
 * Programmatic credentials of the API: service keys (owned by an organization, for CI) and
 * personal access tokens (owned by a user, for scripts). Shapes the tests parse the answers with.
 */
import { z } from "zod";
import { idSchema } from "./conventions";

/** Roles a service key may carry (never `owner`). */
export const SERVICE_KEY_ROLES = ["viewer", "member", "admin"] as const;
export type ServiceKeyRole = (typeof SERVICE_KEY_ROLES)[number];

/** Largest expiry, in days, any service key can have: the bound of the request and of the plugin. */
export const SERVICE_KEY_MAX_DAYS_LIMIT = 36_500;

/** Longest life of a personal token, in days. */
export const PERSONAL_TOKEN_MAX_DAYS = 365;
const expiresAt = z.iso.datetime().nullable();

/** Fields every credential shows; never the hash or the secret. */
const credentialBase = {
  id: idSchema,
  name: z.string(),
  /** The first characters of the secret (prefix included), to recognise a key in a list. */
  start: z.string().nullable(),
  createdAt: z.iso.datetime(),
  expiresAt,
  lastUsedAt: z.iso.datetime().nullable(),
  revokedAt: z.iso.datetime().nullable(),
};

/** A service key as listed. */
export const serviceKeySummarySchema = z.object({
  ...credentialBase,
  role: z.enum(SERVICE_KEY_ROLES),
  /** The only project the key may reach; null for the whole organization. */
  projectId: idSchema.nullable(),
  /** The user who created it; null when unknown. */
  createdBy: idSchema.nullable(),
});

/** A service key with its secret: returned by the create only. */
export const createdServiceKeySchema = serviceKeySummarySchema.extend({
  secret: z.string(),
});

/** A personal access token as listed. */
export const personalTokenSummarySchema = z.object({
  ...credentialBase,
  /** The organization the token is fixed to. */
  organizationId: idSchema,
});

/** A personal token with its secret: returned by the create only. */
export const createdPersonalTokenSchema = personalTokenSummarySchema.extend({
  secret: z.string(),
});
