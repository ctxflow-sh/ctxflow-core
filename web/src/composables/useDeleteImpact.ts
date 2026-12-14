import { useQuery } from "@tanstack/vue-query";
import { ref } from "vue";
import type { DeleteImpact } from "#shared/purge";

/**
 * Impact of a delete for a `DangerZone`, read only when the confirmation opens (and again each
 * time it opens), so the counts are the ones of that moment and nothing is requested before. `impact`
 * stays undefined until the first answer: the dialog shows its loading state, never zeros.
 * `queryKey` comes from the oRPC procedure (`orpc.x.y.queryKey()`) and `read` calls it.
 */
export function useDeleteImpact(
  queryKey: readonly unknown[],
  read: () => Promise<DeleteImpact>,
) {
  const open = ref(false);
  const { data: impact } = useQuery({
    queryKey,
    queryFn: read,
    enabled: open,
    // Stale at once: every opening of the dialog reads the counts again.
    staleTime: 0,
  });
  return { impact, open };
}
