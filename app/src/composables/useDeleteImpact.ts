import {
  useQuery,
  type UndefinedInitialQueryOptions,
  type QueryKey,
} from "@tanstack/vue-query";
import { ref } from "vue";
import type { DeleteImpact } from "@/lib/account-data";

/**
 * Impact of a delete for a `DangerZone`, read only when the confirmation opens (and again each
 * time it opens), so the counts are the ones of that moment and nothing is requested before. `impact`
 * stays undefined until the first answer: the dialog shows its loading state, never zeros.
 * `options` are the query options of the operation that returns the impact (`get...Options(...)`).
 */
export function useDeleteImpact<D extends DeleteImpact, E, K extends QueryKey>(
  options: UndefinedInitialQueryOptions<D, E, D, K>,
) {
  const open = ref(false);
  const { data: impact, refetch: refresh } = useQuery({
    ...options,
    enabled: open,
    // Stale at once: every opening of the dialog reads the counts again.
    staleTime: 0,
  });
  return { impact, open, refresh };
}
