import type { LicenseStatusResponse } from "#shared/license";

/** License status of the instance, from `GET /api/license` (any signed-in user may read it; `canManage` says whether the caller is an instance admin). */
export function useLicenseStatus() {
  const fetcher = useRequestFetch();
  const { data, refresh, error, status } = useAsyncData<LicenseStatusResponse>(
    "license-status",
    () => fetcher<LicenseStatusResponse>("/api/license"),
  );
  return {
    status: data,
    refresh,
    error,
    loading: computed(() => status.value === "pending"),
  };
}

/** Whether the caller is an instance admin: the `canManage` the server computed for `GET /api/license`. */
export function useCanManageLicense() {
  const { status } = useLicenseStatus();
  return computed(() => status.value?.canManage === true);
}
