import { z } from "zod";
import { isoDateTime } from "./contract/conventions";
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
export type TraceSort = (typeof TRACE_SORT_OPTIONS)[number]["value"];
export type SpanSort = (typeof SPAN_SORT_OPTIONS)[number]["value"];
export type SortOption = {
  value: TraceSort | SpanSort;
  label: string;
  field: string;
  header: string;
  direction: "asc" | "desc";
  defaultDirection: "asc" | "desc";
};

const common = z.object({
  from: z.string().datetime({ offset: true }).optional(),
  to: z.string().datetime({ offset: true }).optional(),
  q: z.string().max(200).optional(),
  service: z.string().max(200).optional(),
  status: z.enum(["unset", "ok", "error"]).optional(),
  traceId: z
    .string()
    .regex(/^[0-9a-f]{32}$/)
    .optional(),
  cursor: z.string().min(1).max(2000).optional(),
  limit: z.coerce.number().int().min(1).max(100).default(25),
});
export const tracesQuerySchema = common.extend({
  sort: z
    .enum(TRACE_SORT_OPTIONS.map((option) => option.value))
    .default("newest"),
});
export const spansQuerySchema = common.extend({
  sort: z
    .enum(SPAN_SORT_OPTIONS.map((option) => option.value))
    .default("newest"),
  spanId: z
    .string()
    .regex(/^[0-9a-f]{16}$/)
    .optional(),
});
export const traceRefParamsSchema = z.object({
  environmentId: z.string().min(1),
  traceRef: z.string().regex(/^[A-Za-z0-9_-]{22}$/),
});
/** The pair of hashed refs that opens one received span in the trace explorer. */
export const spanLinkSchema = z.object({
  traceRef: z.string(),
  spanRef: z.string(),
});
export type SpanLink = z.infer<typeof spanLinkSchema>;
/** Query of the trace detail: `span` is a span that must be among the spans returned. */
export const traceDetailQuerySchema = z.object({
  span: z
    .string()
    .regex(/^[A-Za-z0-9_-]{22}$/)
    .optional(),
});
export type SpansQuery = z.infer<typeof spansQuerySchema>;
export type TracesQuery = z.infer<typeof tracesQuerySchema>;
const traceIndexingSchema = z.object({
  state: z.enum(["ready", "building"]),
});
export type TraceIndexing = z.infer<typeof traceIndexingSchema>;
const traceWindowSchema = z.object({
  from: isoDateTime,
  to: isoDateTime,
});
export type TraceWindow = z.infer<typeof traceWindowSchema>;
export const spanSummarySchema = z.object({
  traceRef: z.string(),
  spanRef: z.string(),
  traceId: z.string(),
  spanId: z.string(),
  parentSpanId: z.string().nullable(),
  name: z.string(),
  kind: z.string(),
  serviceName: z.string().nullable(),
  scopeName: z.string().nullable(),
  scopeVersion: z.string().nullable(),
  startedAt: isoDateTime.nullable(),
  endedAt: isoDateTime.nullable(),
  receivedAt: isoDateTime,
  durationMs: z.number().nullable(),
  status: z.string(),
});
export type SpanSummary = z.infer<typeof spanSummarySchema>;
export const traceSummarySchema = z.object({
  traceRef: z.string(),
  traceId: z.string(),
  firstStartedAt: isoDateTime.nullable(),
  lastEndedAt: isoDateTime.nullable(),
  lastReceivedAt: isoDateTime,
  durationMs: z.number().nullable(),
  spanCount: z.number(),
  errorCount: z.number(),
  rootCount: z.number(),
  serviceNames: z.array(z.string()),
  /** Sorted distinct span names (not the title: see `name`). */
  spanNames: z.array(z.string()),
  /** Title of the trace: its root span's name, else its earliest span's. */
  name: z.string(),
});
export type TraceSummary = z.infer<typeof traceSummarySchema>;
export const spanPageSchema = z.object({
  items: z.array(spanSummarySchema),
  nextCursor: z.string().nullable(),
  indexing: traceIndexingSchema,
  window: traceWindowSchema,
});
export type SpanPage = z.infer<typeof spanPageSchema>;
export const tracePageSchema = z.object({
  items: z.array(traceSummarySchema),
  nextCursor: z.string().nullable(),
  indexing: traceIndexingSchema,
  window: traceWindowSchema,
});
export type TracePage = z.infer<typeof tracePageSchema>;
/** Turns and pipeline steps that came from spans of one trace, for the way back. */
const traceLinksSchema = z.object({
  turns: z.array(
    z.object({
      ref: z.string(),
      spanRef: z.string(),
      conversationRef: z.string().nullable(),
      seq: z.number().nullable(),
    }),
  ),
  steps: z.array(
    z.object({
      spanRef: z.string(),
      runRef: z.string(),
      runName: z.string().nullable(),
    }),
  ),
});
export type TraceLinks = z.infer<typeof traceLinksSchema>;
export const traceDetailSchema = z.object({
  summary: traceSummarySchema,
  spans: z.array(spanSummarySchema),
  truncated: z.boolean(),
  missingParentCount: z.number(),
  observation: z.literal("observed"),
  links: traceLinksSchema,
});
export type TraceDetail = z.infer<typeof traceDetailSchema>;
