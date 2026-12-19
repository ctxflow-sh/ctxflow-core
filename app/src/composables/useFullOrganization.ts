import { useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import { getFullOrganization } from "@/generated/api/sdk.gen";
import { apiErrorOf } from "@/lib/errors";
import { useSession } from "@/composables/useSession";

/**
 * The active organization with its members and invitations . The key holds the
 * active organization, so the answer of one organization is never shown under another. A failed
 * call throws: the page shows its error state.
 */
export function useFullOrganization() {
  const session = useSession();
  const activeId = computed(() => session.value?.session.activeOrganizationId);
  return useQuery({
    queryKey: computed(() => ["full-organization", activeId.value ?? null]),
    queryFn: async () => {
      const { data, error } = await getFullOrganization();
      // The client interceptor already turns a failure into an ApiError; this narrows the type.
      if (error) throw error instanceof Error ? error : apiErrorOf(error, 0);
      return data;
    },
    enabled: computed(() => activeId.value != null),
  });
}
