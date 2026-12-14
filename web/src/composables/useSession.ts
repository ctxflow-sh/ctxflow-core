import { ref } from "vue";
import type { AuthSession } from "@/lib/auth-client";
import { useAuthClient } from "@/composables/useAuthClient";

/** Session of the signed-in user: `undefined` until it is loaded, `null` when there is none. Shared by the guard and the shell. */
const session = ref<AuthSession | null | undefined>(undefined);

/** The shared session state. */
export function useSession() {
  return session;
}

/** Loads the session from the auth server into `useSession()` and returns it. */
export async function loadSession(): Promise<AuthSession | null> {
  const { data } = await useAuthClient().getSession();
  session.value = data;
  return data;
}
