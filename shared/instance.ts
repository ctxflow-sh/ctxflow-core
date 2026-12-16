/** What the instance says about itself on the login screen; the contract (`contract/instance.ts`) serves these shapes. */
import { z } from "zod";

/** Terms and privacy links of the login screen (`CTXFLOW_LEGAL_*`). `privacyUrl` is empty when not configured. */
export const legalLinksSchema = z.object({
  termsUrl: z.string(),
  privacyUrl: z.string(),
  termsVersion: z.string(),
});

/** Length of an account password: no composition rules. */
export const PASSWORD_MIN_LENGTH = 12;
export const PASSWORD_MAX_LENGTH = 128;
export const passwordSchema = z
  .string()
  .min(PASSWORD_MIN_LENGTH)
  .max(PASSWORD_MAX_LENGTH);

/** Which sign-in methods are enabled, and whether the instance can send email. */
export const authProvidersSchema = z.object({
  password: z.boolean(),
  /** Password is enabled and no user exists yet: the instance waits for its first admin to sign up. */
  setupOpen: z.boolean(),
  /** At least one email is listed in `CTXFLOW_INSTANCE_ADMINS`: the setup page has someone who may complete it. Never the emails. */
  setupAdminConfigured: z.boolean(),
  magicLink: z.boolean(),
  /** A mail transport is configured. */
  mail: z.boolean(),
  google: z.boolean(),
  github: z.boolean(),
});

/**
 * Chains whose `span` rows are being rebuilt after an upgrade (their projection is older than the
 * running code). `pending` counts at most the cap of the server; `capped` says that more wait.
 */
export const rebuildStatusSchema = z.object({
  pending: z.number().int().min(0),
  capped: z.boolean(),
});

export type LegalLinks = z.infer<typeof legalLinksSchema>;
export type AuthProviders = z.infer<typeof authProvidersSchema>;
