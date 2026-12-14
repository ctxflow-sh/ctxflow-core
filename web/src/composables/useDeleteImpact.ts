import {
  useQuery,
  type QueryFunction,
  type QueryKey,
} from "@tanstack/vue-query";
import { ref } from "vue";
import type { DeleteImpact } from "#shared/purge";

/**
 * Impact of a delete for a `DangerZone`, read only when the confirmation opens (and again each
 * time it opens), so the counts are the ones of that moment and nothing is requested before. `impact`
 * stays undefined until the first answer: the dialog shows its loading state, never zeros.
 * `options` are the query options of the procedure that returns the impact (`queryOptions()`).
 */
export function useDeleteImpact(options: {
  queryKey: QueryKey;
  queryFn: QueryFunction<DeleteImpact>;
}) {
  const open = ref(false);
  const { data: impact, refetch: refresh } = useQuery({
    queryKey: options.queryKey,
    queryFn: options.queryFn,
    enabled: open,
    // Stale at once: every opening of the dialog reads the counts again.
    staleTime: 0,
  });
  return { impact, open, refresh };
}
