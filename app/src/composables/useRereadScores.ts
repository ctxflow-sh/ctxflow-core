import { useQueryClient } from "@tanstack/vue-query";
import { listScoresQueryKey } from "@/generated/api/@tanstack/vue-query.gen";

/** Reads again everything that shows scores, after one was written or removed. */
export function useRereadScores(path: {
  projectId: string;
  environmentId: string;
}): () => Promise<void> {
  const queryClient = useQueryClient();
  return async () => {
    await Promise.all(
      [
        listScoresQueryKey({ path }),
        [{ _id: "getTurn" }],
        [{ _id: "getTrace" }],
        [{ _id: "getChat" }],
        [{ _id: "getConversationScores" }],
      ].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
    );
  };
}
