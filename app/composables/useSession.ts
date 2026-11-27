import type { AuthSession } from "@/lib/auth-client";

/** Session of the current request, shared by the guard and the shell. */
export function useSession() {
  return useState<AuthSession | null | undefined>("session", () => undefined);
}

/**
 * Loads the session into `useSession()`. During SSR it calls the auth handler
 * in-process (never a URL derived from the request Host) and forwards any
 * refreshed session cookie to the browser. In the browser it uses the client.
 */
export async function loadSession(): Promise<AuthSession | null> {
  const state = useSession();
  if (import.meta.server) {
    const event = useRequestEvent();
    state.value = null;
    // In-process call; the client address reaches it through `event.context._platform`
    // (see server/middleware/client-ip.ts).
    await useRequestFetch()<AuthSession | null>("/api/auth/get-session", {
      headers: useRequestHeaders(["cookie", "user-agent"]),
      onResponse: ({ response }) => {
        for (const cookie of response.headers.getSetCookie()) {
          event?.node.res.appendHeader("set-cookie", cookie);
        }
        state.value = response._data ?? null;
      },
    });
  } else {
    const { data } = await useAuthClient().getSession();
    state.value = data;
  }
  return state.value;
}
