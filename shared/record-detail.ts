/**
 * Contract of the record detail page: one record (its data source and id), its writes newest first
 * with the steps around each write, the call that caused it and the request it served, and the
 * turns that read it. One definition for the server and the web. Nothing here carries content: ids,
 * versions, names, counts and times only.
 */
import { z } from "zod";
import { operationViewSchema } from "./call-operations";
import { pageQuerySchema } from "./agent-read";
import { spanLinkSchema } from "./trace-read";

/** Most reads the page lists; `reads.total` counts all of them. */
export const MAX_RECORD_READS = 10;

/**
 * Query of `GET /api/environments/:environmentId/data/record`. `source` is the declared data source
 * (empty: the record has none) and `id` the record id, both as stored: either may hold a `/`.
 * `cursor` and `limit` page the writes (keyset: the cursor is opaque).
 */
export const recordDetailQuerySchema = pageQuerySchema.extend({
  source: z.string().max(4096),
  id: z.string().min(1).max(4096),
});
export type RecordDetailQuery = z.infer<typeof recordDetailQuerySchema>;

/** A step span next to a write: its declared name (or span name), outcome and received span. */
const recordWriteStepSchema = z.object({
  /** `step.name`; the page shows it with `displayName({ kind: "step" })`. */
  name: z.string(),
  status: z.enum(["ok", "failed"]),
  /** `ctxflow.step.attempt`; null when the step does not say it. */
  attempt: z.number().int().nullable(),
  span: spanLinkSchema,
});
export type RecordWriteStep = z.infer<typeof recordWriteStepSchema>;

/** The turn a write ran in, and the tool call when the write was inside one. */
const recordWriteTurnSchema = z.object({
  ref: z.string(),
  /** Order in the conversation; null without one. */
  seq: z.number().int().nullable(),
  /** The tool the write ran in; null: the write ran outside any tool. */
  tool: z.string().nullable(),
});

/**
 * The request a write served: the nearest SERVER span above it with an HTTP method (`POST
 * /api/notes · 200`), or the server span of an MCP `tools/call` (`tools/call save_note`). Safe facts
 * only: method, route template or path without query, status code, tool name.
 */
const recordWriteOriginSchema = z.object({
  protocol: z.enum(["http", "mcp"]),
  /** HTTP method, or the MCP method (`tools/call`). */
  method: z.string(),
  /** HTTP route template (else path), or the MCP tool; null when the span does not say it. */
  target: z.string().nullable(),
  /** HTTP response status code; null for MCP or when the span does not say it. */
  statusCode: z.number().int().nullable(),
  /** `service.name` of the server span. */
  service: z.string().nullable(),
  /** The server span ended with an error status. */
  failed: z.boolean(),
  /** True when the request is further from the write than `call` (or there is no call): show it first. */
  outsideCall: z.boolean(),
  span: spanLinkSchema,
});
export type RecordWriteOrigin = z.infer<typeof recordWriteOriginSchema>;

/** One write of the record: a `record` source event. */
const recordWriteSchema = z.object({
  /** The version the write declared; null when it named none. */
  version: z.string().nullable(),
  /** ISO 8601. */
  writtenAt: z.string(),
  /** The writer: `service.name` of the `data.write` span, else `pipeline`. */
  writer: z.string(),
  /** Outcome of the `data.write` span; null when its step row is missing. */
  status: z.enum(["ok", "failed"]).nullable(),
  /** The `data.write` span; null when the event has no trace. */
  span: spanLinkSchema.nullable(),
  turn: recordWriteTurnSchema.nullable(),
  /** Steps above the write, outermost first (the nearest enclosing step is last). */
  stepsAbove: z.array(recordWriteStepSchema),
  /** Steps directly under the write span, in start order. */
  stepsBelow: z.array(recordWriteStepSchema),
  /** The nearest HTTP, database or MCP call above the write span; null when the trace shows none. */
  call: operationViewSchema.nullable(),
  /** The nearest incoming request above the write span; null when the trace shows none. */
  origin: recordWriteOriginSchema.nullable(),
});
export type RecordWrite = z.infer<typeof recordWriteSchema>;

/** One read of the record by a turn. */
const recordReadSchema = z.object({
  turnRef: z.string(),
  turnSeq: z.number().int().nullable(),
  /** The tool call that returned it. */
  tool: z.string(),
  /** ISO 8601: the start of the turn. */
  readAt: z.string(),
  /** The version of the record the read got, as the tool declared it; null when it declared none. */
  version: z.string().nullable(),
});
export type RecordRead = z.infer<typeof recordReadSchema>;

/** The facts of a record and its latest reads: computed on the first page of the writes only. */
const recordSummarySchema = z.object({
  /** Version of the newest write; null when there is none or it named no version. */
  latestVersion: z.string().nullable(),
  /** ISO 8601 of the newest write; null when the record was only read. */
  lastWrittenAt: z.string().nullable(),
  /** ISO 8601 of the newest turn that read it; null when it was only written. */
  lastReadAt: z.string().nullable(),
  writeCount: z.number().int(),
  reads: z.object({
    total: z.number().int(),
    items: z.array(recordReadSchema),
  }),
});
export type RecordSummary = z.infer<typeof recordSummarySchema>;

export const recordDetailSchema = z.object({
  environmentId: z.string(),
  /** `<source>/<id>`. */
  sourceId: z.string(),
  source: z.string(),
  id: z.string(),
  /** The facts and reads of the record; null on every page after the first (the page keeps the first one). */
  summary: recordSummarySchema.nullable(),
  versions: z.object({
    items: z.array(recordWriteSchema),
    nextCursor: z.string().nullable(),
  }),
});
export type RecordDetail = z.infer<typeof recordDetailSchema>;
