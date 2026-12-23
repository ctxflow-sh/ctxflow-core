import type { LocationQuery, LocationQueryRaw } from "vue-router";

/**
 * Which tab a conversation address shows, and the query it should be rewritten to (null when it already says
 * it). A link to a turn opens Detail; a link to the scores of a turn opens Chat on its answer.
 */
export function conversationView(query: LocationQuery): {
  tab: "chat" | "detail";
  query: LocationQueryRaw | null;
} {
  const { view, turn, panel, ...rest } = query;
  if (view === "detail") return { tab: "detail", query: null };
  if (panel === "scores")
    return {
      tab: "chat",
      query: { ...rest, ...(turn === undefined ? {} : { answer: turn }) },
    };
  if (turn === undefined && panel === undefined)
    return { tab: "chat", query: null };
  return { tab: "detail", query: { ...query, view: "detail" } };
}
