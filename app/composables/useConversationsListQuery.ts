/** The query (filters and cursor) of the conversations list as last shown: the way back from a turn restores it. */
export function useConversationsListQuery() {
  return useState<Record<string, string>>(
    "conversations-list-query",
    () => ({}),
  );
}
