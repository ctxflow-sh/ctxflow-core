/**
 * Programmatic credentials of the API: service keys (owned by an organization, for CI) and
 * personal access tokens (owned by a user, for scripts). Shared by the server and the contract.
 */
import { z } from "zod";
import { idSchema } from "./contract/conventions";

/** The two kinds of credential, as the `config_id` of the `apikey` table holds them. */
export type CredentialKind = "service" | "personal";

/** Public prefix of the secret of each kind. */
export const CREDENTIAL_PREFIXES = {
  service: "ctxs_",
  personal: "ctxp_",
} as const satisfies Record<CredentialKind, string>;

/** Roles a service key may carry (never `owner`). */
export const SERVICE_KEY_ROLES = ["viewer", "member", "admin"] as const;
export type ServiceKeyRole = (typeof SERVICE_KEY_ROLES)[number];

/** Longest life of a service key, in days, when the instance does not set `CTXFLOW_SERVICE_KEY_MAX_DAYS`; also the expiry of a key created without one. */
export const SERVICE_KEY_DEFAULT_MAX_DAYS = 90;

/** Largest expiry, in days, any service key can have: the bound of the request and of the plugin. */
export const SERVICE_KEY_MAX_DAYS_LIMIT = 36_500;

/**
 * Rate limit of one service key or personal token, read at request time (no copy in the key's row):
 * about `maxRequests` per sliding window of `windowSeconds`. The count is an approximation: the
 * requests of the previous fixed window weigh by the part of the sliding window that still covers it
 * (`server/credentials/credentials.repo.ts`, `consumeRate`).
 */
export const API_KEY_RATE_LIMIT = {
  windowSeconds: 60,
  maxRequests: 600,
} as const;

/** Longest life of a personal token, in days. */
export const PERSONAL_TOKEN_MAX_DAYS = 365;

const nameSchema = z.string().trim().min(1).max(80);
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
export type ServiceKeySummary = z.infer<typeof serviceKeySummarySchema>;

/** Body of the create of a service key. */
export const createServiceKeySchema = z.object({
  name: nameSchema,
  role: z.enum(SERVICE_KEY_ROLES),
  projectId: idSchema.optional(),
  /** Days until it expires; omitted = the instance maximum (90 days unless `CTXFLOW_SERVICE_KEY_MAX_DAYS` sets another). */
  expiresInDays: z
    .number()
    .int()
    .min(1)
    .max(SERVICE_KEY_MAX_DAYS_LIMIT)
    .optional(),
});
export type CreateServiceKey = z.infer<typeof createServiceKeySchema>;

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
export type PersonalTokenSummary = z.infer<typeof personalTokenSummarySchema>;

/** Body of the create of a personal token. */
export const createPersonalTokenSchema = z.object({
  name: nameSchema,
  /** Days until it expires: required, at most one year. */
  expiresInDays: z.number().int().min(1).max(PERSONAL_TOKEN_MAX_DAYS),
});
export type CreatePersonalToken = z.infer<typeof createPersonalTokenSchema>;

/** A personal token with its secret: returned by the create only. */
export const createdPersonalTokenSchema = personalTokenSummarySchema.extend({
  secret: z.string(),
});
