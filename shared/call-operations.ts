/**
 * Contract of the calls the read API shows: the HTTP, database and MCP operations of a turn,
 * the records a tool wrote, and the window every aggregate takes. One definition for the
 * server and the web: the types are inferred from the schemas. Nothing here carries content: no
 * query, fragment, userinfo, SQL, arguments or results.
 */
import { z } from "zod";
import { isoDateTime, isoDateTimeOffset } from "./contract/conventions";
import { spanLinkSchema } from "./trace-read";
import {
  accessBasisSchema,
  declaredOperationSchema,
  operationAccessSchema,
} from "./operation-access";

/** One operation of a turn: an HTTP, database or MCP call, or the pair of an MCP call. */
export const operationViewSchema = z.object({
  id: z.number().int(),
  /** The received span of the call, for the trace explorer. */
  span: spanLinkSchema,
  protocol: z.enum(["http", "db", "mcp"]),
  /**
   * Sides that reported it, `client` first. An MCP call whose client and server spans paired is
   * one line with both; one side alone is "server side, unpaired" or its client twin missing.
   */
  sides: z.array(z.enum(["client", "server"])),
  /** The client and the server span are one call. False for a call seen from one side only. */
  paired: z.boolean(),
  /** HTTP method, database operation or MCP method (the `span.app_operation` column). */
  method: z.string().nullable(),
  scheme: z.string().nullable(),
  host: z.string().nullable(),
  port: z.number().int().nullable(),
  /** Real path, table or MCP resource, without query or fragment. */
  target: z.string().nullable(),
  /** Grouping key of `target`; `templateDerived` says it was guessed from the path. */
  targetTemplate: z.string().nullable(),
  templateDerived: z.boolean(),
  /** Database system (`db.system.name`). */
  system: z.string().nullable(),
  /** MCP server. */
  serverName: z.string().nullable(),
  statusCode: z.number().int().nullable(),
  status: z.enum(["ok", "error"]).nullable(),
  /** `ctxflow.data.operation` of the call itself (`update`, `delete` stay visible). */
  declaredOperation: declaredOperationSchema.nullable(),
  access: operationAccessSchema,
  /** What decided `access`; `method` is what the UI shows as "by method". */
  accessBasis: accessBasisSchema,
  /** An MCP protocol method (`initialize`, `ping`...): grouped per turn. */
  protocolCall: z.boolean(),
  /** ISO 8601. */
  startedAt: isoDateTime,
  endedAt: isoDateTime.nullable(),
  /** Milliseconds between the two; null when the span has no end. */
  durationMs: z.number().nullable(),
  /** The JSON-RPC HTTP calls under this MCP call (its transport), folded here, never counted as calls of the tool. */
  get transport() {
    return z.array(operationViewSchema);
  },
});
export type OperationView = z.infer<typeof operationViewSchema>;

/** A step span as the turn shows it: name, outcome and time. */
const stepSummarySchema = z.object({
  /** The received span of the step, for the trace explorer. */
  span: spanLinkSchema,
  /** `ctxflow.step.name`, else the span name (`step.name`). */
  name: z.string(),
  status: z.enum(["ok", "failed"]),
  /** `ctxflow.step.attempt`; null when the step does not say it. */
  attempt: z.number().nullable(),
  /** ISO 8601. */
  startedAt: isoDateTime,
  /** Milliseconds between start and end; null when the span has no end. */
  durationMs: z.number().nullable(),
});
export type StepSummary = z.infer<typeof stepSummarySchema>;

/** A step in the chain of a record write: `around` runs above the write, `inside` runs under its span. */
const writeStepViewSchema = stepSummarySchema.extend({
  relation: z.enum(["around", "inside"]),
  /** Nesting level among the steps of the same relation (0 is the outermost `around`, the first `inside`). */
  depth: z.number(),
});
export type WriteStepView = z.infer<typeof writeStepViewSchema>;

/** A record a `data.write` declared as written: "wrote <source> · <id> v8". */
const recordWriteViewSchema = z.object({
  /** The record as `<source>/<id>` (the id of the source event). */
  sourceId: z.string(),
  /** The declared data source and record id as the write stored them: either may hold a `/`, so they are never re-split from `sourceId`. */
  source: z.string(),
  id: z.string(),
  version: z.string().nullable(),
  /** The writer: `service.name` of the span, else `pipeline`. */
  writer: z.string(),
  /** ISO 8601. */
  observedAt: isoDateTime,
  /** The received `data.write` span that reported the record; null when the event carries none. */
  span: spanLinkSchema.nullable(),
  /** The step of that span (status, time, duration); null when the trace has no step row for it. */
  write: stepSummarySchema.nullable(),
  /** Steps around the write (between its tool and it, outermost first) and inside it, in trace order. */
  steps: z.array(writeStepViewSchema),
});
export type RecordWriteView = z.infer<typeof recordWriteViewSchema>;

/** What a tool call, or "Outside a tool", did in the turn. */
export const callActivitySchema = z.object({
  operations: z.array(operationViewSchema),
  writes: z.array(recordWriteViewSchema),
  /** The JSON-RPC HTTP calls of the MCP call this tool call is (a `tools/call`), folded under it. */
  transport: z.array(operationViewSchema),
});
export type CallActivity = z.infer<typeof callActivitySchema>;

/** MCP protocol calls of the turn, one line to unfold: "N protocol calls (initialize, tools/list)". */
export const protocolCallsSchema = z.object({
  count: z.number(),
  /** Distinct methods in order of first call. */
  methods: z.array(z.string()),
  operations: z.array(operationViewSchema),
});
export type ProtocolCalls = z.infer<typeof protocolCallsSchema>;

/** The HTTP transport of one model call, folded under it. */
export const modelTransportSchema = z.object({
  /** Span id of the model call. */
  llmCallRef: z.string(),
  /** The received span of the model call, for the trace explorer. */
  llmCall: spanLinkSchema,
  operations: z.array(operationViewSchema),
});
export type ModelTransport = z.infer<typeof modelTransportSchema>;

// ---------------------------------------------------------------------------------------------
// Window of the aggregates
// ---------------------------------------------------------------------------------------------

/** Longest window an aggregate takes. The UI defaults to the last 24 hours. */
const MAX_WINDOW_DAYS = 30;
export const MAX_WINDOW_MS = MAX_WINDOW_DAYS * 24 * 3_600_000;

/** `from` inclusive and `to` exclusive, both required, at most 30 days apart. */
export const windowFields = {
  from: z.iso.datetime({ offset: true }),
  to: z.iso.datetime({ offset: true }),
};

/** `superRefine` rule of a query with `windowFields`: `from` before `to`, at most 30 days apart (400 otherwise). */
export function checkWindow(
  q: { from: string; to: string },
  ctx: z.RefinementCtx,
): void {
  const span = new Date(q.to).getTime() - new Date(q.from).getTime();
  if (span <= 0) {
    ctx.addIssue({
      code: "custom",
      message: "`from` must be before `to`",
      path: ["from"],
    });
  } else if (span > MAX_WINDOW_MS) {
    ctx.addIssue({
      code: "custom",
      message: `the window is at most ${MAX_WINDOW_DAYS} days`,
      path: ["to"],
    });
  }
}

/** The window as the API applied it, echoed back (ISO 8601). */
export const appliedWindowSchema = z.object({
  from: isoDateTimeOffset,
  to: isoDateTimeOffset,
});
export type AppliedWindow = z.infer<typeof appliedWindowSchema>;
