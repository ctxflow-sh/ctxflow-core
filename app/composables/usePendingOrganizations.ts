import { z } from "zod";
import { pendingOrganizationSchema } from "#shared/purge";

/**
 * Organizations of the user that are in their grace period (the API lists only those the user owns).
 * Browser-only and quiet: a failure leaves the list empty. Shared by key, so a refresh reaches all.
 */
export function usePendingOrganizations() {
  const { data, status, refresh } = useFetch("/api/organization/deleted", {
    key: "pending-organizations",
    server: false,
    lazy: true,
    default: () => [],
    transform: (raw) => z.array(pendingOrganizationSchema).parse(raw),
  });
  return {
    pending: computed(() => data.value ?? []),
    loaded: computed(
      () => status.value === "success" || status.value === "error",
    ),
    refresh,
  };
}
