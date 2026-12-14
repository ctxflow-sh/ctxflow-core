import { useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import { useAuthClient } from "@/composables/useAuthClient";
import { useSession } from "@/composables/useSession";

/** Organizations of the signed-in user and the active one; one shared query, keyed by the active organization. */
export function useOrganizations() {
  const session = useSession();
  const activeId = computed(() => session.value?.session.activeOrganizationId);
  const query = useQuery({
    queryKey: computed(() => ["organizations", activeId.value ?? null]),
    queryFn: async () => {
      const { data, error } = await useAuthClient().organization.list();
      if (error) {
        console.warn("Could not load the organizations.", error);
        return [];
      }
      return data;
    },
  });
  const organizations = computed(() => query.data.value ?? []);
  const active = computed(() =>
    organizations.value.find((o) => o.id === activeId.value),
  );
  return {
    activeId,
    organizations,
    active,
    refresh: () => query.refetch(),
  };
}
