import { useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import { getLicenseStatusOptions } from "@/generated/api/@tanstack/vue-query.gen";

/** License status of the instance (any signed-in user may read it; `canManage` says whether the caller is an instance admin). */
export function useLicenseStatus() {
  const query = useQuery(getLicenseStatusOptions());
  return {
    status: query.data,
    refresh: () => query.refetch(),
    error: query.error,
    loading: computed(() => query.isPending.value),
  };
}

/** Whether the caller is an instance admin: the `canManage` the server computed for the license status. */
export function useCanManageLicense() {
  const { status } = useLicenseStatus();
  return computed(() => status.value?.canManage === true);
}
