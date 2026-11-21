import { createClient, type AuthClient } from "@/lib/auth-client";

/** Browser auth client. Call only from event handlers, never during SSR. */
export function useAuthClient(): AuthClient {
  return createClient();
}
