import { useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import { useSession } from "@/composables/useSession";
import { getEntitlementsOptions } from "@/generated/api/@tanstack/vue-query.gen";

/**
 * What the active organization may use. It only hides what the server would refuse anyway: the
 * server enforces every paid feature. A limit that is absent has no limit. Without an active
 * organization the plan is `free`; a user who is no longer a member of it gets 403.
 */
export function useEntitlements() {
  const session = useSession();
  const orgId = computed(() => session.value?.session.activeOrganizationId);
  const options = getEntitlementsOptions();
  // The key holds the active organization, so switching it never shows the data of the old one.
  const query = useQuery({
    ...options,
    queryKey: computed(() => [...options.queryKey, orgId.value ?? null]),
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
    refresh: () => query.refetch(),
  };
}
