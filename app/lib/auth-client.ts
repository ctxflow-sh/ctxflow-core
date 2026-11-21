import { createAuthClient } from "better-auth/vue";
import {
  magicLinkClient,
  organizationClient,
} from "better-auth/client/plugins";

/** Typed Better Auth client. `baseURL` is the app origin (needed during SSR). */
export function createClient(baseURL: string) {
  return createAuthClient({
    baseURL,
    plugins: [magicLinkClient(), organizationClient()],
  });
}

export type AuthClient = ReturnType<typeof createClient>;
