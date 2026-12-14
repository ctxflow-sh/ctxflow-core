import { toValue, type MaybeRefOrGetter } from "vue";
import { orpc } from "@/lib/orpc";
import { useWindowRead, type ViewReads } from "@/composables/useWindowRead";

type IssueCountsInput = Exclude<
  NonNullable<
    Parameters<
      typeof orpc.envActivity.conversations.issueCounts.queryOptions
    >[0]
  >["input"],
  symbol
>;

/** The slice of conversations that is counted: the input of the read without its environment. */
export type IssueCountsSlice = Omit<IssueCountsInput, "environmentId">;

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
      orpc.envActivity.conversations.issueCounts.queryOptions({
        input: { environmentId, ...toValue(slice) },
      }),
    secondary: true,
  });
}
