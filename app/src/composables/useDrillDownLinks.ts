/** The links from a figure of the landing view to the page behind it. */
import { useRoute, type RouteLocationRaw } from "vue-router";

/** What a block with drill-down links takes from the page. */
export interface DrillDown {
  /** The range of the page. */
  range: { from: string; to: string };
  pathOf: (segment: string) => string;
}

/** Reads `page` at each call, so call it inside a `computed` or a template. */
export function useDrillDownLinks(page: DrillDown) {
  // A preset is remembered by itself; a custom range travels in the link.
  const route = useRoute();
  return {
    /** The conversations of the range with `issue`. */
    conversations: (issue: string): RouteLocationRaw => ({
      path: page.pathOf("conversations"),
      query: { ...page.range, issue },
    }),
    /** A view that keeps its own range unless the page has a custom one. */
    view: (segment: string): RouteLocationRaw =>
      typeof route.query.from === "string" && typeof route.query.to === "string"
        ? { path: page.pathOf(segment), query: { ...page.range } }
        : page.pathOf(segment),
  };
}
