import type { LicenseStatus } from "#shared/license";

/** License status of the instance, from `GET /api/license` (any signed-in user may read it). */
export function useLicenseStatus() {
  const fetcher = useRequestFetch();
  const { data, refresh, error, status } = useAsyncData<LicenseStatus>(
    "license-status",
    () => fetcher<LicenseStatus>("/api/license"),
  );
  return {
    status: data,
    refresh,
    error,
    loading: computed(() => status.value === "pending"),
  };
}

/** Owner of the active organization: the proxy of the server rule for instance admin and org owner. */
export function useCanManageLicense() {
  const { can } = useOrgRole();
  return computed(() => can({ organization: ["delete"] }));
}
