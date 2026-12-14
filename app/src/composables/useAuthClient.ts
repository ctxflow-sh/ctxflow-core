import { createClient, type AuthClient } from "@/lib/auth-client";

let client: AuthClient | undefined;

/** The browser auth client (one per page load). */
export function useAuthClient(): AuthClient {
  client ??= createClient();
  return client;
}
