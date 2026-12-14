import { createAuthClient } from "better-auth/vue";
import {
  magicLinkClient,
  organizationClient,
} from "better-auth/client/plugins";
import { ac, roles } from "#shared/access";

/** Typed Better Auth client for the browser (same-origin, no baseURL). */
export function createClient() {
  return createAuthClient({
    plugins: [magicLinkClient(), organizationClient({ ac, roles })],
  });
}

export type AuthClient = ReturnType<typeof createClient>;
export type AuthSession = AuthClient["$Infer"]["Session"];
