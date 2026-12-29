import { useQueryClient } from "@tanstack/vue-query";
import { useActiveEnvironment } from "@/composables/useActiveEnvironment";
import { useSession } from "@/composables/useSession";
import { abortWindowReads } from "@/composables/useWindowRead";
import { signOut as signOutRequest } from "@/generated/api/sdk.gen";

/**
 * Ends the session and drops everything this browser holds for it. Resolves false, with nothing dropped, when the
 * server refuses; the caller says what the user sees next.
 */
export function useSignOut() {
  const session = useSession();
  const queryClient = useQueryClient();
  const { clear: forgetEnvironment } = useActiveEnvironment();

  return async function signOut(): Promise<boolean> {
    const { error } = await signOutRequest();
    if (error) return false;
    forgetEnvironment();
    abortWindowReads();
    queryClient.clear();
    session.value = null;
    return true;
  };
}
