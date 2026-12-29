/** The words for what a tool did: its name, its operations, the records it wrote and the destinations of a group of calls. */
import { UNNAMED_TOOL } from "#shared/agent-read";
import type {
  AnalyticsCallActivityBody as CallActivity,
  AnalyticsOperationView as OperationView,
} from "@/generated/api/types.gen";
import { formatMs } from "@/lib/format";

/** `access` of an operation: read, write or unknown. */
export type OperationAccess = OperationView["access"];

/** What the app declared with `ctxflow.data.operation`. */
export type DeclaredOperation = NonNullable<OperationView["declaredOperation"]>;

/** Where a tool call ran: crossed a process boundary, or inside the agent. */
export const REMOTE_HINT =
  "Remote: the call crossed a process boundary (client and server spans).";

export const LOCAL_HINT =
  "Local: the tool ran inside the agent process; there is no server span.";

/** The name of a tool for people: the tool without a name is "Unnamed tool". */
export function toolLabel(toolName: string): string {
  return toolName === UNNAMED_TOOL ? "Unnamed tool" : toolName;
}

/** A call or a write is something to list under a tool or under "Outside a tool". */
export function hasActivity(a: CallActivity): boolean {
  return a.operations.length > 0 || a.writes.length > 0;
}

/** `host` or `host:port`; null without a host. */
function hostPort(host: string | null, port: number | null): string | null {
  if (host === null) return null;
  return port === null ? host : `${host}:${port}`;
}

/** The words that name a call: method, then target; empty when it has neither. */
function methodTarget(method: string | null, target: string | null): string {
  return [method, target].filter((p) => p !== null).join(" ");
}

/** Parts of the line of an HTTP call; one with nothing at all reads `HTTP`. */
function httpParts(op: OperationView, withOutcome: boolean): string[] {
  const head = methodTarget(op.method, op.target);
  const host = hostPort(op.host, op.port);
  if (head === "" && host === null) return ["HTTP"];
  const status =
    op.statusCode === null || !withOutcome ? "" : String(op.statusCode);
  return [head, host ?? "", status];
}

/**
 * The line of an operation, parts joined by ` · `: `POST /customers/1003 · api.example.com · 201 ·
 * 120 ms`, `UPDATE client.orders · postgresql · 12 ms`, `resources/read · files-mcp · file:///a.pdf`. A
 * part the span did not report is left out. `withOutcome: false` leaves out the status code and the duration.
 */
export function operationText(
  op: OperationView,
  { withOutcome = true }: { withOutcome?: boolean } = {},
): string {
  const parts: string[] = [];
  if (op.protocol === "http") {
    parts.push(...httpParts(op, withOutcome));
  } else if (op.protocol === "db") {
    const head = methodTarget(op.method, op.target);
    parts.push(head === "" ? "Database" : head, op.system ?? "");
  } else {
    parts.push(op.method ?? "MCP", op.serverName ?? "", op.target ?? "");
  }
  if (withOutcome && op.durationMs !== null)
    parts.push(formatMs(op.durationMs));
  return parts.filter((p) => p !== "").join(" · ");
}

/** The mark of an operation's access: an HTTP `write` says by method when the method decided it; a database verb is plain. */
export function accessMark(op: OperationView): string {
  return op.protocol === "http" &&
    op.access === "write" &&
    op.accessBasis === "method"
    ? "write (by method)"
    : op.access;
}

/** `8` as `v8`; a version that is no plain number stays as the writer declared it. */
export function writtenVersion(version: string | null): string | null {
  if (version === null) return null;
  return /^\d+$/.test(version) ? `v${version}` : version;
}

/** A written record: `orders · 1003 v8`; a record with no source is just its id. */
export function recordText(w: {
  source: string;
  id: string;
  version: string | null;
}): string {
  const record = w.source === "" ? w.id : `${w.source} · ${w.id}`;
  return [record, writtenVersion(w.version) ?? ""]
    .filter((p) => p !== "")
    .join(" ");
}

/** The line of a record write: `wrote orders · 1003 v8`. */
export function writeText(w: {
  source: string;
  id: string;
  version: string | null;
}): string {
  return `wrote ${recordText(w)}`;
}

/** The note of a tool that declared an operation: `declared read · observed write` when they differ. */
export function declaredText(
  declared: DeclaredOperation,
  observed: OperationAccess | null,
  mismatch: boolean,
): string {
  return mismatch && observed !== null
    ? `declared ${declared} · observed ${observed}`
    : `declared ${declared}`;
}

/** A median or p95 in milliseconds, rounded; empty when no call reported a duration. */
export function formatStat(ms: number | null): string {
  return ms === null ? "" : formatMs(Math.round(ms));
}

const TARGET_FALLBACK = { http: "HTTP", db: "Database", mcp: "MCP" } as const;

/** Parts after the method and target of a destination, by protocol: an MCP call names its server and resource. */
const TARGET_PARTS = {
  http: (head: string, t: { host: string | null }) => [head, t.host ?? ""],
  db: (head: string, t: { system?: string | null }) => [head, t.system ?? ""],
  mcp: (head: string, t: { host: string | null; target: string | null }) => [
    head,
    t.host ?? "",
    t.target ?? "",
  ],
} as const;

/**
 * The destination of a group of calls (Tools, App calls): `POST /customers/{id} · api.example.com`,
 * `UPDATE client.orders · postgresql`, `resources/read · files-mcp · file:///a.pdf`. A part the
 * calls did not report is left out. The caller marks a derived template.
 */
export function targetText(t: {
  protocol: "http" | "db" | "mcp";
  method?: string | null;
  host: string | null;
  system?: string | null;
  target: string | null;
}): string {
  const head = methodTarget(
    t.method ?? null,
    t.protocol === "mcp" ? null : t.target,
  );
  const parts = TARGET_PARTS[t.protocol](head, t);
  const text = parts.filter((p) => p !== "").join(" · ");
  return text === "" ? TARGET_FALLBACK[t.protocol] : text;
}
