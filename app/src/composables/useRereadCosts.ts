import { useQueryClient } from "@tanstack/vue-query";
import { within } from "@/lib/time-limit";

/** Reads again everything that shows a cost, after a price was written or removed. */
export function useRereadCosts(): () => Promise<void> {
  const queryClient = useQueryClient();
  return async () => {
    const reads = Promise.all(
      [
        [{ _id: "getTurn" }],
        [{ _id: "getTurnNeighbours" }],
        [{ _id: "listConversationTurns" }],
        [{ _id: "listConversations" }],
        [{ _id: "getChat" }],
      ].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
    );
    await within(reads);
  };
}
