import { z } from "zod";

/** Default and bounds of `textRetentionDays`. */
export const DEFAULT_TEXT_RETENTION_DAYS = 30;
export const MAX_TEXT_RETENTION_DAYS = 3650;

/** Text settings of a project: «Store text» and how many days the text is kept. */
export const projectSettingsSchema = z.object({
  storeText: z.boolean(),
  textRetentionDays: z.number().int(),
});

/** Bounds of `ledgerRetentionDays`. */
export const MAX_LEDGER_RETENTION_DAYS = 3650;

/** Settings of an environment: how many days its evidence is kept (null = forever). */
export const environmentSettingsSchema = z.object({
  ledgerRetentionDays: z.number().int().nullable(),
});

/** Environments created with every project. */
export const DEFAULT_ENVIRONMENTS = [
  { name: "Development", slug: "dev" },
  { name: "Staging", slug: "staging" },
  { name: "Production", slug: "prod" },
] as const;

/** Why ingestion rejected a request that can be attributed to a key (`ctxflow_record_api_key_rejection`). */
export const API_KEY_REJECTION_REASONS = ["revoked", "wrong_secret"] as const;
export type ApiKeyRejectionReason = (typeof API_KEY_REJECTION_REASONS)[number];

/** An API key as listed: never includes the hash or the secret. */
export const apiKeySummarySchema = z.object({
  id: z.string(),
  name: z.string(),
  prefix: z.string(),
  /** ISO 8601 timestamps, as sent over the wire. */
  createdAt: z.iso.datetime(),
  lastUsedAt: z.iso.datetime().nullable(),
  revokedAt: z.iso.datetime().nullable(),
  /** Last 401 of ingestion attributed to the key (ISO 8601) and why; null when none. */
  lastRejectedAt: z.iso.datetime().nullable(),
  lastRejectionReason: z.enum(API_KEY_REJECTION_REASONS).nullable(),
  /** Id of the key that replaced this one in a rotation; null when it was never rotated. */
  replacedById: z.string().nullable(),
});
export type ApiKeySummary = z.infer<typeof apiKeySummarySchema>;

/** Response of the create endpoint: the only time the full secret is returned. */
export const createdApiKeySchema = apiKeySummarySchema.extend({
  secret: z.string(),
});
