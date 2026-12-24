import { useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import { useSession } from "@/composables/useSession";
import { getEntitlementsQueryKey } from "@/generated/api/@tanstack/vue-query.gen";
import { getEntitlements } from "@/generated/api/sdk.gen";

/**
 * What the active organization may use. It only hides what the server would refuse anyway: the
 * server enforces every paid feature. A limit that is absent has no limit. Without an active
 * organization the plan is `free`; a user who is no longer a member of it gets 403.
 */
export function useEntitlements() {
  const session = useSession();
  const orgId = computed(() => session.value?.session.activeOrganizationId);
  // The key holds the active organization, so switching it never shows the data of the old one.
  const query = useQuery({
    queryKey: computed(() => [
      ...getEntitlementsQueryKey(),
      orgId.value ?? null,
    ]),
    queryFn: async ({ signal }) =>
      (await getEntitlements({ signal, throwOnError: true })).data,
  });
  const entitlements = query.data;

  function hasFeature(name: string): boolean {
    return entitlements.value?.features.some((f) => f.name === name) ?? false;
  }

  function getLimit(name: string): number | null {
    return entitlements.value?.limits[name] ?? null;
  }

  return {
    entitlements,
    hasFeature,
    getLimit,
    /** True until the first answer or error. */
    pending: query.isPending,
    /** True while a request runs, the first one or a retry. */
    fetching: query.isFetching,
    refresh: () => query.refetch(),
  };
}
