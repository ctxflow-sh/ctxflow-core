import { keepPreviousData, useInfiniteQuery } from "@tanstack/vue-query";
import { computed, type MaybeRefOrGetter, toValue } from "vue";
import type { RunItem } from "#shared/pipelines";
import { listPipelineRunItemsInfiniteOptions } from "@/generated/api/@tanstack/vue-query.gen";

/** Items per page of the list under the graph. */
const PAGE = 50;

interface RunItemsFilter {
  kind: string | null;
  step: string | null;
  edge: string | null;
}

/**
 * The items a run generated, a keyset page at a time (`loadMore`), narrowed by kind, step or edge. `kinds`
 * counts the whole run whatever the filter. Waits for `enabled`.
 */
export function useRunItems(
  environmentId: string,
  runRef: string,
  filter: MaybeRefOrGetter<RunItemsFilter>,
  enabled: MaybeRefOrGetter<boolean>,
) {
  const query = useInfiniteQuery(
    computed(() => {
      const f = toValue(filter);
      return {
        ...listPipelineRunItemsInfiniteOptions({
          input: (cursor: string | undefined) => ({
            environmentId,
            runRef,
            limit: PAGE,
            ...(f.kind === null ? {} : { kind: f.kind }),
            ...(f.step === null ? {} : { step: f.step }),
            ...(f.edge === null ? {} : { edge: f.edge }),
            ...(cursor === undefined ? {} : { cursor }),
          }),
          initialPageParam: undefined,
          getNextPageParam: (last) => last.nextCursor ?? undefined,
        }),
        enabled: toValue(enabled),
        // A new filter keeps the rows and kind chips on screen until its own page arrives: the chip the
        // reader pressed (and holds the focus) is not unmounted, and the table does not flash.
        placeholderData: keepPreviousData,
      };
    }),
  );
  const pages = computed(() => query.data.value?.pages ?? []);
  const items = computed<RunItem[]>(() => pages.value.flatMap((p) => p.items));
  return {
    items,
    kinds: computed(() => pages.value[0]?.kinds ?? []),
    truncated: computed(() => pages.value[0]?.truncated ?? false),
    pending: query.isPending,
    error: query.error,
    hasMore: query.hasNextPage,
    loadingMore: query.isFetchingNextPage,
    /** The rows are those of the previous filter while the new one loads: nobody pages from them. */
    stale: query.isPlaceholderData,
    loadMore: () => {
      if (!query.isPlaceholderData.value) void query.fetchNextPage();
    },
    refetch: () => void query.refetch(),
  };
}
