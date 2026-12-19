import { keepPreviousData, useInfiniteQuery } from "@tanstack/vue-query";
import { computed, type MaybeRefOrGetter, toValue } from "vue";
import { listPipelineRunItemsInfiniteQueryKey } from "@/generated/api/@tanstack/vue-query.gen";
import { listPipelineRunItems } from "@/generated/api/sdk.gen";
import type {
  AnalyticsRunItem as RunItem,
  AnalyticsRunItemsPage as RunItemsPage,
} from "@/generated/api/types.gen";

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
      const request = {
        path: { environmentId, runRef },
        query: {
          limit: PAGE,
          ...(f.kind === null ? {} : { kind: f.kind }),
          ...(f.step === null ? {} : { step: f.step }),
          ...(f.edge === null ? {} : { edge: f.edge }),
        },
      };
      return {
        queryKey: listPipelineRunItemsInfiniteQueryKey(request),
        queryFn: async ({
          pageParam,
          signal,
        }: {
          pageParam: string | undefined;
          signal: AbortSignal;
        }) =>
          (
            await listPipelineRunItems({
              path: request.path,
              query: {
                ...request.query,
                ...(pageParam === undefined ? {} : { cursor: pageParam }),
              },
              signal,
              throwOnError: true,
            })
          ).data,
        initialPageParam: undefined as string | undefined,
        getNextPageParam: (last: RunItemsPage) => last.nextCursor ?? undefined,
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
