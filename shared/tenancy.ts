import { z } from "zod";

/** Organization name: trimmed, 1-80 characters, no control, format or line-separator characters. */
export const organizationNameSchema = z
  .string()
  .trim()
  .min(1)
  .max(80)
  .regex(/^[^\p{Cc}\p{Cf}\p{Zl}\p{Zp}]+$/u, "Invalid characters in the name");

/**
 * Fields of the Better Auth member endpoints (`update-member-role`, `remove-member`, `leave`)
 * that the server checks for the last-owner and admin-owner rules before the endpoint runs.
 */
export const memberChangeBodySchema = z.object({
  // Empty strings are accepted: Better Auth reads them as missing, and the guard must too.
  organizationId: z.string().optional(),
  memberId: z.string().optional(),
  memberIdOrEmail: z.string().optional(),
  role: z.union([z.string(), z.array(z.string())]).optional(),
});

/** Body of `POST /api/organization/transfer-ownership`. */
export const transferOwnershipSchema = z.object({
  memberId: z.string().min(1),
});

/** Body of `POST /api/projects` and of `PATCH /api/projects/:id` (rename: the slug is the stable identifier and stays). */
export const createProjectSchema = z.object({
  name: z.string().trim().min(1).max(80),
});

/** Default and bounds of `textRetentionDays`. */
export const DEFAULT_TEXT_RETENTION_DAYS = 30;
export const MAX_TEXT_RETENTION_DAYS = 3650;

/** Body of `PATCH /api/projects/:id/settings`: the settings to change (at least one). */
export const projectSettingsPatchSchema = z
  .object({
    storeText: z.boolean().optional(),
    textRetentionDays: z
      .number()
      .int()
      .min(1)
      .max(MAX_TEXT_RETENTION_DAYS)
      .optional(),
  })
  .refine(
    (v) => v.storeText !== undefined || v.textRetentionDays !== undefined,
    "Nothing to change",
  );

/** Text settings of a project: «Store text» and how many days the text is kept. */
export const projectSettingsSchema = z.object({
  storeText: z.boolean(),
  textRetentionDays: z.number().int(),
});
export type ProjectSettings = z.infer<typeof projectSettingsSchema>;

/** Bounds of `ledgerRetentionDays`. */
export const MAX_LEDGER_RETENTION_DAYS = 3650;

/** Settings of an environment: how many days its evidence is kept (null = forever). */
export const environmentSettingsSchema = z.object({
  ledgerRetentionDays: z.number().int().nullable(),
});
export type EnvironmentSettings = z.infer<typeof environmentSettingsSchema>;

/** Body of `PATCH /api/projects/:id/environments/:environmentId/settings`. */
export const environmentSettingsPatchSchema = z.object({
  ledgerRetentionDays: z
    .number()
    .int()
    .min(1)
    .max(MAX_LEDGER_RETENTION_DAYS)
    .nullable(),
});

/** Body of `POST /api/projects/:id/environments` and of `PATCH .../environments/:environmentId` (rename: the slug stays). */
export const createEnvironmentSchema = z.object({
  name: z.string().trim().min(1).max(40),
});

/** Environments created with every project. */
export const DEFAULT_ENVIRONMENTS = [
  { name: "Development", slug: "dev" },
  { name: "Staging", slug: "staging" },
  { name: "Production", slug: "prod" },
] as const;

/**
 * Body of `POST /api/projects/:id/environments/:environmentId/api-keys` and of
 * `POST .../api-keys/:keyId/rotate` (the name of the new key; the old key is linked to it by
 * `replacedById` and keeps working until it is revoked).
 */
export const createApiKeySchema = z.object({
  name: z.string().trim().min(1).max(80),
});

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
export type CreatedApiKey = z.infer<typeof createdApiKeySchema>;
