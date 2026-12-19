import { useQuery } from "@tanstack/vue-query";
import { computed, toValue, type MaybeRefOrGetter } from "vue";
import type { PurgePendingDeletionBody as PendingDeletion } from "@/generated/api/types.gen";

/**
 * What is deleted but can still be restored, from a listing that only owners/admins may read.
 * Quiet: a 403 (or any failure) leaves the list empty instead of showing an error, and nothing is
 * requested while `enabled` is false. `queryKey` comes from the generated client
 * (`list...QueryKey()`) and `read` calls the operation.
 */
export function usePendingDeletions(
  queryKey: MaybeRefOrGetter<readonly unknown[]>,
  read: () => Promise<PendingDeletion[]>,
  enabled: MaybeRefOrGetter<boolean>,
) {
  const query = useQuery({
    queryKey: computed(() => toValue(queryKey)),
    queryFn: read,
    enabled: computed(() => toValue(enabled)),
    retry: false,
  });
  const list = computed(() =>
    toValue(enabled) ? (query.data.value ?? []) : [],
  );
  return { list, refresh: () => query.refetch() };
}
