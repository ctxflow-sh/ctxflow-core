const commonOptions = [
  {
    value: "newest",
    label: "Newest received",
    field: "received",
    header: "Received",
    direction: "desc",
    defaultDirection: "desc",
  },
  {
    value: "oldest",
    label: "Oldest received",
    field: "received",
    header: "Received",
    direction: "asc",
    defaultDirection: "desc",
  },
  {
    value: "duration_desc",
    label: "Longest observed duration",
    field: "duration",
    header: "Duration",
    direction: "desc",
    defaultDirection: "desc",
  },
  {
    value: "duration_asc",
    label: "Shortest observed duration",
    field: "duration",
    header: "Duration",
    direction: "asc",
    defaultDirection: "desc",
  },
  {
    value: "name_asc",
    label: "NAME name A–Z",
    field: "name",
    header: "NAME",
    direction: "asc",
    defaultDirection: "asc",
  },
  {
    value: "name_desc",
    label: "NAME name Z–A",
    field: "name",
    header: "NAME",
    direction: "desc",
    defaultDirection: "asc",
  },
  {
    value: "service_asc",
    label: "Service A–Z",
    field: "service",
    header: "SERVICE",
    direction: "asc",
    defaultDirection: "asc",
  },
  {
    value: "service_desc",
    label: "Service Z–A",
    field: "service",
    header: "SERVICE",
    direction: "desc",
    defaultDirection: "asc",
  },
] as const;
export const TRACE_SORT_OPTIONS = [
  ...commonOptions.map((o) => ({
    ...o,
    label: o.label.replace("NAME", "Trace"),
    header:
      o.field === "duration"
        ? "Observed duration"
        : o.header.replace("NAME", "Trace").replace("SERVICE", "Services"),
  })),
  {
    value: "spans_asc",
    label: "Fewest spans",
    field: "spans",
    header: "Spans",
    direction: "asc",
    defaultDirection: "desc",
  },
  {
    value: "spans_desc",
    label: "Most spans",
    field: "spans",
    header: "Spans",
    direction: "desc",
    defaultDirection: "desc",
  },
  {
    value: "errors_asc",
    label: "Fewest errors",
    field: "errors",
    header: "Errors",
    direction: "asc",
    defaultDirection: "desc",
  },
  {
    value: "errors_desc",
    label: "Most errors",
    field: "errors",
    header: "Errors",
    direction: "desc",
    defaultDirection: "desc",
  },
] as const;
export const SPAN_SORT_OPTIONS = [
  ...commonOptions.map((o) => ({
    ...o,
    label: o.label.replace("NAME", "Span"),
    header: o.header.replace("NAME", "Span").replace("SERVICE", "Service"),
  })),
  {
    value: "status_asc",
    label: "Status A–Z",
    field: "status",
    header: "Status",
    direction: "asc",
    defaultDirection: "asc",
  },
  {
    value: "status_desc",
    label: "Status Z–A",
    field: "status",
    header: "Status",
    direction: "desc",
    defaultDirection: "asc",
  },
] as const;
/** Longest received window a trace or span read accepts (the range picker offers up to 90 days). */
export const MAX_TRACE_WINDOW_MS = 366 * 86400000;
/**
 * Longest window accepted with a sort that no index serves. Only `newest` and `oldest` follow the
 * received-time index; every other sort (`duration_*`, `name_*`, `service_*`, `status_*` and the
 * trace sorts `spans_*` and `errors_*`) reads and sorts every row of the window: 33 s for 31 days on
 * 1M spans (duration), 16.5 s for traces by name on 5M. One day stays under a second. Refused with
 * the code `sort_window_too_long`; lift it only when an index serves the sort.
 */
export const MAX_UNINDEXED_SORT_WINDOW_MS = 86400000;
/** Said wherever a sort is unavailable for a window longer than `MAX_UNINDEXED_SORT_WINDOW_MS`. */
export const LONG_WINDOW_SORT_HINT =
  "Other sorts need a range of 1 day or less.";
/** The sorts that follow the received-time index. */
export const INDEXED_SORTS: readonly string[] = ["newest", "oldest"];
type TraceSort = (typeof TRACE_SORT_OPTIONS)[number]["value"];
type SpanSort = (typeof SPAN_SORT_OPTIONS)[number]["value"];
export type SortOption = {
  value: TraceSort | SpanSort;
  label: string;
  field: string;
  header: string;
  direction: "asc" | "desc";
  defaultDirection: "asc" | "desc";
};
