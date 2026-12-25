import { useQuery } from "@tanstack/vue-query";
import { computed, type ComputedRef, type Ref } from "vue";
import { getVersionCheckOptions } from "@/generated/api/@tanstack/vue-query.gen";
import { versionNotice, type VersionNotice } from "@/lib/version-view";

/** The server asks about new versions once a day, so reading its answer every hour is plenty. */
const REFRESH_MS = 60 * 60 * 1000;

/**
 * The version notice of the instance, read only while `enabled` (the call is refused to anyone but
 * an instance admin). Null when there is nothing to say or the read failed.
 */
export function useVersionNotice(
  enabled: Ref<boolean>,
): ComputedRef<VersionNotice | null> {
  const { data, isError } = useQuery({
    ...getVersionCheckOptions(),
    enabled,
    staleTime: REFRESH_MS,
    refetchInterval: REFRESH_MS,
    refetchOnWindowFocus: true,
  });
  return computed(() =>
    enabled.value && !isError.value && data.value !== undefined
      ? versionNotice(data.value)
      : null,
  );
}
