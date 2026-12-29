import { watch } from "vue";
import type { useKeysetPager } from "@/composables/useKeysetPager";
import type { ViewReads } from "@/composables/useWindowRead";

/**
 * Ties a keyset pager to the range of the view of `reads`: a new range starts again from the newest
 * page, and a range that is put back (the user's Cancel) brings its page back with it.
 */
export function usePagerRange(
  reads: ViewReads,
  pager: ReturnType<typeof useKeysetPager>,
): void {
  watch(reads.env.rangeKey, () => {
    if (!reads.env.restoring.value) pager.reset();
  });
  reads.restorePoint(pager.snapshot, pager.restore);
}
