import { z } from "zod";

/** Organization name: trimmed, 1-80 characters, no control, format or line-separator characters. */
export const organizationNameSchema = z
  .string()
  .trim()
  .min(1)
  .max(80)
  .regex(/^[^\p{Cc}\p{Cf}\p{Zl}\p{Zp}]+$/u, "Invalid characters in the name");

/** Body of `POST /api/projects`. */
export const createProjectSchema = z.object({
  name: z.string().trim().min(1).max(80),
});

/** Body of `POST /api/projects/:id/environments`. */
export const createEnvironmentSchema = z.object({
  name: z.string().trim().min(1).max(40),
});

/** Environments created with every project. */
export const DEFAULT_ENVIRONMENTS = [
  { name: "Development", slug: "dev" },
  { name: "Staging", slug: "staging" },
  { name: "Production", slug: "prod" },
] as const;

/** Body of `POST /api/projects/:id/environments/:environmentId/api-keys`. */
export const createApiKeySchema = z.object({
  name: z.string().trim().min(1).max(80),
});

/** An API key as listed: never includes the hash or the secret. */
export interface ApiKeySummary {
  id: string;
  name: string;
  prefix: string;
  /** ISO 8601 timestamps, as sent over the wire. */
  createdAt: string;
  lastUsedAt: string | null;
  revokedAt: string | null;
}

/** Response of the create endpoint: the only time the full secret is returned. */
export interface CreatedApiKey extends ApiKeySummary {
  secret: string;
}
