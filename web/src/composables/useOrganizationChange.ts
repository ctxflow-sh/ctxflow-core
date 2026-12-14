import { useQueryClient } from "@tanstack/vue-query";
import { useActiveEnvironment } from "@/composables/useActiveEnvironment";
import { loadSession } from "@/composables/useSession";

/**
 * What to run right after the active organization changed (switch, create, accept an invitation,
 * restore): query keys do not hold the organization, so every cached answer belongs to the old one
 * and goes before any page of the new one reads. Call it BEFORE navigating.
 */
export function useOrganizationChange() {
  const queryClient = useQueryClient();
  const { clear: forgetEnvironment } = useActiveEnvironment();
  return async function afterOrganizationChange(): Promise<void> {
    forgetEnvironment();
    await queryClient.cancelQueries();
    // The session first: readers that fetch again after the reset then key on the new organization.
    await loadSession();
    // Reset (not remove): mounted readers drop the old data and fetch again at once.
    await queryClient.resetQueries();
  };
}
