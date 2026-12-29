import { useInfiniteQuery } from "@tanstack/vue-query";
import { computed, toValue, type MaybeRefOrGetter } from "vue";
import { listScoresInfiniteQueryKey } from "@/generated/api/@tanstack/vue-query.gen";
import { listScores } from "@/generated/api/sdk.gen";
import { cursorPages } from "@/lib/cursor-pages";

/** The current scores of a conversation itself, not of its answers. A null ref reads nothing. */
export function useConversationScoreRows(
  path: { projectId: string; environmentId: string },
  conversationRef: MaybeRefOrGetter<string | null>,
) {
  const query = useInfiniteQuery(
    computed(() => {
      const ref = toValue(conversationRef);
      const input = { conversationRef: ref ?? "", limit: 100 };
      return {
        queryKey: listScoresInfiniteQueryKey({ path, query: input }),
        ...cursorPages(
          async (at, signal) =>
            (
              await listScores({
                path,
                query: { ...input, ...at },
                signal,
                throwOnError: true,
              })
            ).data,
        ),
        refetchOnMount: "always" as const,
        enabled: ref !== null,
      };
    }),
  );
  return {
    rows: computed(() => query.data.value?.pages.flatMap((p) => p.items) ?? []),
    loading: computed(
      () => toValue(conversationRef) !== null && query.isPending.value,
    ),
    failed: computed(() => query.isError.value),
    more: computed(() => query.hasNextPage.value),
    fetchMore: () => void query.fetchNextPage(),
    retry: () => void query.refetch(),
  };
}

export type ConversationScoreRows = ReturnType<typeof useConversationScoreRows>;
