import { useInfiniteQuery } from "@tanstack/vue-query";
import { computed, toValue, type MaybeRefOrGetter } from "vue";
import { getChatInfiniteQueryKey } from "@/generated/api/@tanstack/vue-query.gen";
import { getChat } from "@/generated/api/sdk.gen";
import type { AnalyticsChatBody } from "@/generated/api/types.gen";

/** What a chat is of: exactly one of the three. */
export type ChatSource =
  { conversationRef: string } | { turnRef: string } | { traceId: string };

/** Turns per page of a chat. */
const PAGE = 20;

/**
 * The chat of a conversation (or of one turn that has none), in pages that load in both directions from the
 * turn the source names, or from the first one. A null source reads nothing.
 */
export function useChat(
  environmentId: string,
  source: MaybeRefOrGetter<ChatSource | null>,
) {
  const query = useInfiniteQuery(
    computed(() => {
      const from = toValue(source);
      return {
        queryKey: getChatInfiniteQueryKey({
          path: { environmentId },
          query: { ...from, limit: PAGE, ownScores: true },
        }),
        queryFn: async ({
          pageParam,
          signal,
        }: {
          pageParam: string | undefined;
          signal: AbortSignal;
        }) =>
          (
            await getChat({
              path: { environmentId },
              query: {
                ...from,
                limit: PAGE,
                // A chat shows the annotations of the person who reads it; the others are asked for apart.
                ownScores: true,
                ...(pageParam === undefined ? {} : { cursor: pageParam }),
              },
              signal,
              throwOnError: true,
            })
          ).data,
        initialPageParam: undefined as string | undefined,
        getNextPageParam: (last: AnalyticsChatBody) =>
          last.nextCursor ?? undefined,
        getPreviousPageParam: (first: AnalyticsChatBody) =>
          first.prevCursor ?? undefined,
        enabled: from !== null,
      };
    }),
  );
  return {
    query,
    /** What the chat is of, from its first loaded page. */
    head: computed(() => query.data.value?.pages[0]),
    turns: computed(
      () => query.data.value?.pages.flatMap((p) => p.turns) ?? [],
    ),
  };
}

export type Chat = ReturnType<typeof useChat>;
