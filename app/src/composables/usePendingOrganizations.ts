import { useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import { orpc } from "@/lib/orpc";

/**
 * Organizations of the user that are in their grace period (the API lists only those the user owns).
 * Quiet: a failure leaves the list empty. Shared by key, so a refresh reaches all.
 */
export function usePendingOrganizations() {
  const query = useQuery(orpc.org.deleted.list.queryOptions());
  return {
    pending: computed(() => query.data.value ?? []),
    loaded: computed(() => query.isSuccess.value || query.isError.value),
    refresh: () => query.refetch(),
  };
}
