import { useQuery } from "@tanstack/vue-query";
import { useEventListener } from "@vueuse/core";
import { computed } from "vue";
import { useSession } from "@/composables/useSession";
import { getUsageQueryKey } from "@/generated/api/@tanstack/vue-query.gen";
import { getUsage } from "@/generated/api/sdk.gen";

const USAGE_REFRESH_MS = 5 * 60_000;

/**
 * Month usage of the active organization (`GET /api/v1/usage`). The key holds the organization, so
 * every caller shares one request and a switch never shows the data of the old one.
 */
export function useUsage() {
  const session = useSession();
  const orgId = computed(() => session.value?.session.activeOrganizationId);
  const query = useQuery({
    queryKey: computed(() => [...getUsageQueryKey(), orgId.value ?? null]),
    queryFn: async ({ signal }) =>
      (await getUsage({ signal, throwOnError: true })).data,
    enabled: computed(() => orgId.value != null),
    refetchInterval: USAGE_REFRESH_MS,
  });
  useEventListener("focus", () => void query.refetch());
  return {
    usage: query.data,
    isFetching: query.isFetching,
    refresh: () => query.refetch(),
  };
}
