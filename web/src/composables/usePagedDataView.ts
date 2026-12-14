import { watch } from "vue";
import { useKeysetPager } from "@/composables/useKeysetPager";
import {
  useWindowRead,
  type EnvironmentView,
  type ViewReads,
  type WindowCall,
  type WindowRead,
} from "@/composables/useWindowRead";

/** What a paged data view asks: the environment, the range and the cursor of the page. */
interface PagedInput {
  environmentId: string;
  from: string;
  to: string;
  cursor: string | undefined;
}

/**
 * Reads one page of a cursor-paginated data view of the environment (`query` builds the call of
 * a `data` procedure from the range and the cursor)
 * for the current range, with the pager: a new range starts again from the first page and the
 * fetch runs again when the environment gets its data. The read belongs to `reads` (the loading
 * state of the page).
 */
export function usePagedDataView<T extends { nextCursor: string | null }>(
  reads: ViewReads,
  env: EnvironmentView,
  query: (input: PagedInput) => WindowCall<T>,
): WindowRead<T> & {
  pager: ReturnType<typeof useKeysetPager>;
  older: () => void;
} {
  const pager = useKeysetPager();
  const { data, error, status, refresh } = useWindowRead<T>(reads, {
    query: () =>
      query({
        environmentId: env.environmentId,
        ...env.range.value,
        cursor: pager.cursor.value,
      }),
  });
  watch(env.rangeKey, () => {
    if (!env.restoring.value) pager.reset();
  });
  reads.restorePoint(pager.snapshot, pager.restore);
  env.refreshWhenReady(refresh);
  /** Moves to the next page, when the current one says there is one. */
  function older(): void {
    const next = data.value?.nextCursor;
    if (next) pager.older(next);
  }
  return { data, error, status, refresh, pager, older };
}
