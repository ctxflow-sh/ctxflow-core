interface Remembered {
  environmentId: string;
  query: Record<string, string>;
}

/** Name of the state that holds the remembered query (cleared with the active environment). */
export const CONVERSATIONS_QUERY_STATE = "conversations-list-query";

/**
 * The query (filters and cursor) of the conversations list of `environmentId` as last shown: the
 * way back from a turn restores it. It is remembered for one environment at a time, so the filters
 * of one environment never apply to the list of another.
 */
export function useConversationsListQuery(environmentId: string) {
  const state = useState<Remembered | null>(
    CONVERSATIONS_QUERY_STATE,
    () => null,
  );
  return computed<Record<string, string>>({
    get: () =>
      state.value?.environmentId === environmentId ? state.value.query : {},
    set: (query) => {
      state.value = { environmentId, query };
    },
  });
}
