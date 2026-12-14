import { computed, ref } from "vue";

interface Remembered {
  environmentId: string;
  query: Record<string, string>;
}

/** The query remembered for the list, one environment at a time. */
const remembered = ref<Remembered | null>(null);

/** Forgets the remembered query (the active environment is cleared: sign-out, organization switch). */
export function forgetConversationsQuery(): void {
  remembered.value = null;
}

/**
 * The query (filters and cursor) of the conversations list of `environmentId` as last shown: the
 * way back from a turn restores it. It is remembered for one environment at a time, so the filters
 * of one environment never apply to the list of another.
 */
export function useConversationsListQuery(environmentId: string) {
  return computed<Record<string, string>>({
    get: () =>
      remembered.value?.environmentId === environmentId
        ? remembered.value.query
        : {},
    set: (query) => {
      remembered.value = { environmentId, query };
    },
  });
}
