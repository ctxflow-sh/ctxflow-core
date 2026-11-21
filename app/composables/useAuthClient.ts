import { createClient, type AuthClient } from "@/lib/auth-client";

/** Auth client bound to the current request origin. */
export function useAuthClient(): AuthClient {
  return createClient(useRequestURL().origin);
}
