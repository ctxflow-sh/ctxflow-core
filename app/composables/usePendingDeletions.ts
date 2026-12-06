import { z } from "zod";
import { pendingDeletionSchema } from "#shared/purge";

/**
 * What is deleted but can still be restored, from a listing route that only owners/admins may read.
 * Browser-only and quiet: a 403 (or any failure) leaves the list empty instead of showing an error.
 */
export function usePendingDeletions(
  url: MaybeRefOrGetter<string>,
  enabled: MaybeRefOrGetter<boolean>,
) {
  const { data, execute, refresh } = useFetch(url, {
    server: false,
    lazy: true,
    immediate: false,
    default: () => [],
    transform: (raw) => z.array(pendingDeletionSchema).parse(raw),
  });
  watch(
    () => toValue(enabled),
    (on) => on && void execute(),
    {
      immediate: true,
    },
  );
  const list = computed(() => (toValue(enabled) ? (data.value ?? []) : []));
  return { list, refresh };
}
