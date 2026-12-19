import { toValue, type MaybeRefOrGetter } from "vue";
import { useWindowRead, type ViewReads } from "@/composables/useWindowRead";
import type { Options } from "@/generated/api/sdk.gen";
import type { GetConversationIssueCountsData } from "@/generated/api/types.gen";
import { getConversationIssueCountsOptions } from "@/generated/api/@tanstack/vue-query.gen";

/** The slice of conversations that is counted: the input of the read without its environment. */
type IssueCountsSlice = NonNullable<
  Options<GetConversationIssueCountsData>["query"]
>;

/**
 * Conversations with each issue over a slice, as a secondary read of the view: the bars fill in
 * when they arrive and the figures do not wait for them.
 */
export function useIssueCounts(
  reads: ViewReads,
  environmentId: string,
  slice: MaybeRefOrGetter<IssueCountsSlice>,
) {
  return useWindowRead(reads, {
    query: () =>
      getConversationIssueCountsOptions({
        path: { environmentId },
        query: { ...toValue(slice) },
      }),
    secondary: true,
  });
}
