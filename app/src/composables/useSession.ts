import { ref } from "vue";
import { getSession } from "@/generated/api/sdk.gen";
import type { AuthSessionBody } from "@/generated/api/types.gen";
import { errorStatus } from "@/lib/errors";

/** The session of a signed-in user, as the server answers it. */
export type AuthSession = AuthSessionBody;

/** Session of the signed-in user: `undefined` until it is loaded, `null` when there is none. Shared by the guard and the shell. */
const session = ref<AuthSession | null | undefined>(undefined);

/** The shared session state. */
export function useSession() {
  return session;
}

/** Pauses, in ms, before each new try when the session read fails for a reason that says nothing about the user. */
const RETRY_DELAYS_MS = [500, 1000, 2000, 4000, 8000];

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

/** A failed read says nothing about the sign-in when it was throttled (429), a server error (5xx) or no answer at all. */
function isTransient(status: number | undefined): boolean {
  return (
    status === undefined || status === 0 || status === 429 || status >= 500
  );
}

/**
 * Loads the session from the auth server into `useSession()` and returns it. A throttled, failed or unanswered read is
 * tried again with a growing pause and is never taken as "signed out": when every try fails the last known session is
 * kept, or the error is thrown if there is none.
 */
export async function loadSession(): Promise<AuthSession | null> {
  let failure: unknown;
  for (let attempt = 0; attempt <= RETRY_DELAYS_MS.length; attempt++) {
    if (attempt > 0) await wait(RETRY_DELAYS_MS[attempt - 1] ?? 0);
    try {
      const { data, error } = await getSession();
      if (error === null || error === undefined) {
        session.value = data ?? null;
        return data ?? null;
      }
      if (!isTransient(errorStatus(error) ?? undefined)) {
        session.value = null;
        return null;
      }
      failure = error;
    } catch (e) {
      failure = e;
    }
  }
  if (session.value !== undefined) return session.value;
  throw failure instanceof Error
    ? failure
    : new Error("The session could not be read");
}
