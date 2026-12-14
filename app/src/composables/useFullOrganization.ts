import { useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import { useAuthClient } from "@/composables/useAuthClient";
import { useSession } from "@/composables/useSession";

/**
 * The active organization with its members and invitations (Better Auth). The key holds the
 * active organization, so the answer of one organization is never shown under another. A failed
 * call throws: the page shows its error state.
 */
export function useFullOrganization() {
  const session = useSession();
  const activeId = computed(() => session.value?.session.activeOrganizationId);
  return useQuery({
    queryKey: computed(() => ["full-organization", activeId.value ?? null]),
    queryFn: async () => {
      const { data, error } =
        await useAuthClient().organization.getFullOrganization();
      if (error) throw error;
      return data;
    },
    enabled: computed(() => activeId.value != null),
  });
}
