import { useInfiniteQuery, type QueryKey } from "@tanstack/vue-query";
import { computed } from "vue";
import { cursorPages } from "@/lib/cursor-pages";

/** A list over an API that pages by `nextCursor`, read page by page as the person asks for more. */
export function useCursorList<Item>(
  queryKey: QueryKey,
  read: (
    at: { cursor?: string },
    signal: AbortSignal,
  ) => Promise<{ items: Item[]; nextCursor: string | null }>,
) {
  const query = useInfiniteQuery({
    queryKey,
    ...cursorPages(read),
    refetchOnMount: "always",
  });
  return {
    items: computed(
      () => query.data.value?.pages.flatMap((page) => page.items) ?? [],
    ),
    loading: computed(() => query.isPending.value),
    failed: computed(() => query.isError.value),
    hasMore: computed(() => query.hasNextPage.value),
    loadingMore: computed(() => query.isFetchingNextPage.value),
    /** Any read is running, a reread of the pages included. */
    fetching: computed(() => query.isFetching.value),
    fetchMore: () => void query.fetchNextPage(),
    retry: () => void query.refetch(),
  };
}

export type CursorList<Item> = ReturnType<typeof useCursorList<Item>>;
