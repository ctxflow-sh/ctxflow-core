import { z } from "zod";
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
  sort: z.enum(["newest", "oldest", "duration_desc"]).default("newest"),
});
export const tracesQuerySchema = common;
export const spansQuerySchema = common.extend({
  spanId: z
    .string()
    .regex(/^[0-9a-f]{16}$/)
    .optional(),
});
export const traceRefParamsSchema = z.object({
  environmentId: z.string().min(1),
  traceRef: z.string().regex(/^[A-Za-z0-9_-]{22}$/),
});
export type SpansQuery = z.infer<typeof spansQuerySchema>;
export type TracesQuery = z.infer<typeof tracesQuerySchema>;
export type TraceIndexing = { state: "ready" | "building" };
export type TraceWindow = { from: string; to: string };
export interface SpanSummary {
  traceRef: string;
  spanRef: string;
  traceId: string;
  spanId: string;
  parentSpanId: string | null;
  name: string;
  kind: string;
  serviceName: string | null;
  scopeName: string | null;
  scopeVersion: string | null;
  startedAt: string | null;
  endedAt: string | null;
  receivedAt: string;
  durationMs: number | null;
  status: string;
}
export interface TraceSummary {
  traceRef: string;
  traceId: string;
  firstStartedAt: string | null;
  lastEndedAt: string | null;
  lastReceivedAt: string;
  durationMs: number | null;
  spanCount: number;
  errorCount: number;
  rootCount: number;
  serviceNames: string[];
  spanNames: string[];
}
export interface SpanPage {
  items: SpanSummary[];
  nextCursor: string | null;
  indexing: TraceIndexing;
  window: TraceWindow;
}
export interface TracePage {
  items: TraceSummary[];
  nextCursor: string | null;
  indexing: TraceIndexing;
  window: TraceWindow;
}
export interface TraceDetail {
  summary: TraceSummary;
  spans: SpanSummary[];
  truncated: boolean;
  missingParentCount: number;
  observation: "observed";
}
