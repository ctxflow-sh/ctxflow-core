/**
 * Contract of the calls the read API shows (6-2): the HTTP, database and MCP operations of a turn,
 * the records a tool wrote, and the window every aggregate takes (D18). One definition for the
 * server and the web: the types are inferred from the schemas. Nothing here carries content: no
 * query, fragment, userinfo, SQL, arguments or results (AC12).
 */
import { z } from "zod";
import {
  ACCESS_BASIS_VALUES,
  ACCESS_VALUES,
  DECLARED_OPERATION_VALUES,
} from "./operation-access";

const access = z.enum(ACCESS_VALUES);
const accessBasis = z.enum(ACCESS_BASIS_VALUES);
const declaredOperation = z.enum(DECLARED_OPERATION_VALUES);

/** One operation of a turn: an HTTP, database or MCP call, or the pair of an MCP call. */
export const operationViewSchema = z.object({
  id: z.number(),
  protocol: z.enum(["http", "db", "mcp"]),
  /**
   * Sides that reported it, `client` first. An MCP call whose client and server spans paired is
   * one line with both; one side alone is "server side, unpaired" or its client twin missing.
   */
  sides: z.array(z.enum(["client", "server"])),
  /** The client and the server span are one call (R3). False for a call seen from one side only. */
  paired: z.boolean(),
  /** HTTP method, database operation or MCP method (the column is `call_operation.operation`). */
  method: z.string().nullable(),
  scheme: z.string().nullable(),
  host: z.string().nullable(),
  port: z.number().nullable(),
  /** Real path, table or MCP resource, without query or fragment. */
  target: z.string().nullable(),
  /** Grouping key of `target`; `templateDerived` says it was guessed from the path (D16). */
  targetTemplate: z.string().nullable(),
  templateDerived: z.boolean(),
  /** Database system (`db.system.name`). */
  system: z.string().nullable(),
  /** MCP server (D19). */
  serverName: z.string().nullable(),
  statusCode: z.number().nullable(),
  status: z.enum(["ok", "error"]).nullable(),
  /** `ctxflow.data.operation` of the call itself (`update`, `delete` stay visible). */
  declaredOperation: declaredOperation.nullable(),
  access,
  /** What decided `access`; `method` is what the UI shows as "by method". */
  accessBasis,
  /** An MCP protocol method (`initialize`, `ping`...): grouped per turn (D12). */
  protocolCall: z.boolean(),
  startedAt: z.iso.datetime(),
  endedAt: z.iso.datetime().nullable(),
  /** Milliseconds between the two; null when the span has no end. */
  durationMs: z.number().nullable(),
});
export type OperationView = z.infer<typeof operationViewSchema>;

/** A record a `data.write` declared as written: "wrote <source> · <id> v8" (D6, D7). */
export const recordWriteViewSchema = z.object({
  /** The record as `<source>/<id>` (the id of the source event). */
  sourceId: z.string(),
  /** Source and id told apart at the last `/` (an id with a `/` is cut there); the full ref is `sourceId`. */
  source: z.string(),
  id: z.string(),
  version: z.string().nullable(),
  /** The writer: `service.name` of the span, else `pipeline`. */
  writer: z.string(),
  observedAt: z.iso.datetime(),
});
export type RecordWriteView = z.infer<typeof recordWriteViewSchema>;

/** What a tool call, or "Outside a tool", did in the turn. */
export const callActivitySchema = z.object({
  operations: z.array(operationViewSchema),
  writes: z.array(recordWriteViewSchema),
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

/** The HTTP transport of one model call, folded under it (R2). */
export const modelTransportSchema = z.object({
  /** Span id of the model call (`call_operation.llm_call_ref`). */
  llmCallRef: z.string(),
  operations: z.array(operationViewSchema),
});
export type ModelTransport = z.infer<typeof modelTransportSchema>;

/** `a/b/42` into the source `a/b` and the id `42`; no `/` gives an empty source. */
export function splitRecordRef(sourceId: string): {
  source: string;
  id: string;
} {
  const cut = sourceId.lastIndexOf("/");
  return cut < 0
    ? { source: "", id: sourceId }
    : { source: sourceId.slice(0, cut), id: sourceId.slice(cut + 1) };
}

// ---------------------------------------------------------------------------------------------
// Window of the aggregates (D18)
// ---------------------------------------------------------------------------------------------

/** Longest window an aggregate takes. The UI defaults to the last 24 hours. */
export const MAX_WINDOW_DAYS = 30;
export const DEFAULT_WINDOW_HOURS = 24;
const MAX_WINDOW_MS = MAX_WINDOW_DAYS * 24 * 3_600_000;

/** `from` inclusive and `to` exclusive, both required, at most 30 days apart (AC11). */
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

/** The window as the API applied it, echoed back. */
export const appliedWindowSchema = z.object({
  from: z.iso.datetime(),
  to: z.iso.datetime(),
});
export type AppliedWindow = z.infer<typeof appliedWindowSchema>;
