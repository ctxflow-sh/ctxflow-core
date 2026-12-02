/**
 * Contract of the calls the read API shows (6-2): the HTTP, database and MCP operations of a turn,
 * the records a tool wrote, and the window every aggregate takes (D18). One definition for the
 * server and the web: the types are inferred from the schemas. Nothing here carries content: no
 * query, fragment, userinfo, SQL, arguments or results (AC12).
 */
import { z } from "zod";
import type {
  AccessBasis,
  DeclaredOperation,
  OperationAccess,
} from "./operation-access";

/** One operation of a turn: an HTTP, database or MCP call, or the pair of an MCP call. */
export interface OperationView {
  id: number;
  protocol: "http" | "db" | "mcp";
  /**
   * Sides that reported it, `client` first. An MCP call whose client and server spans paired is
   * one line with both; one side alone is "server side, unpaired" or its client twin missing.
   */
  sides: ("client" | "server")[];
  /** The client and the server span are one call (R3). False for a call seen from one side only. */
  paired: boolean;
  /** HTTP method, database operation or MCP method (the column is `call_operation.operation`). */
  method: string | null;
  scheme: string | null;
  host: string | null;
  port: number | null;
  /** Real path, table or MCP resource, without query or fragment. */
  target: string | null;
  /** Grouping key of `target`; `templateDerived` says it was guessed from the path (D16). */
  targetTemplate: string | null;
  templateDerived: boolean;
  /** Database system (`db.system.name`). */
  system: string | null;
  /** MCP server (D19). */
  serverName: string | null;
  statusCode: number | null;
  status: "ok" | "error" | null;
  /** `ctxflow.data.operation` of the call itself (`update`, `delete` stay visible). */
  declaredOperation: DeclaredOperation | null;
  access: OperationAccess;
  /** What decided `access`; `method` is what the UI shows as "by method". */
  accessBasis: AccessBasis;
  /** An MCP protocol method (`initialize`, `ping`...): grouped per turn (D12). */
  protocolCall: boolean;
  /** ISO 8601. */
  startedAt: string;
  endedAt: string | null;
  /** Milliseconds between the two; null when the span has no end. */
  durationMs: number | null;
  /** The JSON-RPC HTTP calls under this MCP call (its transport), folded here, never counted as calls of the tool. */
  transport: OperationView[];
}

/** A record a `data.write` declared as written: "wrote <source> · <id> v8" (D6, D7). */
export interface RecordWriteView {
  /** The record as `<source>/<id>` (the id of the source event). */
  sourceId: string;
  /** Source and id told apart at the last `/` (an id with a `/` is cut there); the full ref is `sourceId`. */
  source: string;
  id: string;
  version: string | null;
  /** The writer: `service.name` of the span, else `pipeline`. */
  writer: string;
  /** ISO 8601. */
  observedAt: string;
}

/** What a tool call, or "Outside a tool", did in the turn. */
export interface CallActivity {
  operations: OperationView[];
  writes: RecordWriteView[];
  /** The JSON-RPC HTTP calls of the MCP call this tool call is (a `tools/call`), folded under it. */
  transport: OperationView[];
}

/** MCP protocol calls of the turn, one line to unfold: "N protocol calls (initialize, tools/list)". */
export interface ProtocolCalls {
  count: number;
  /** Distinct methods in order of first call. */
  methods: string[];
  operations: OperationView[];
}

/** The HTTP transport of one model call, folded under it (R2). */
export interface ModelTransport {
  /** Span id of the model call (`call_operation.llm_call_ref`). */
  llmCallRef: string;
  operations: OperationView[];
}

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
const MAX_WINDOW_DAYS = 30;
export const MAX_WINDOW_MS = MAX_WINDOW_DAYS * 24 * 3_600_000;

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

/** The window as the API applied it, echoed back (ISO 8601). */
export interface AppliedWindow {
  from: string;
  to: string;
}
