/** What the instance says about itself on the login screen; the contract (`contract/instance.ts`) serves these shapes. */
import { z } from "zod";

/** Terms and privacy links of the login screen (`CTXFLOW_LEGAL_*`). `privacyUrl` is empty when not configured. */
export const legalLinksSchema = z.object({
  termsUrl: z.string(),
  privacyUrl: z.string(),
  termsVersion: z.string(),
});

/** Which optional sign-in methods are configured. */
export const authProvidersSchema = z.object({
  google: z.boolean(),
  github: z.boolean(),
});

export type LegalLinks = z.infer<typeof legalLinksSchema>;
export type AuthProviders = z.infer<typeof authProvidersSchema>;
