/**
 * View model of a call: the lines of an operation and of a destination, the names of tools and
 * the figures of a tool row. Pure functions over the read contracts; a part the span did not
 * report is left out, never a default.
 */
import { UNNAMED_TOOL } from "#shared/agent-read";
import type { OperationView } from "#shared/call-operations";

/** `420 ms`, `2.1 s`. */
export function formatMs(ms: number): string {
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)} s` : `${ms} ms`;
}

/** The name of a tool for people: the tool without a name is "Unnamed tool". */
export function toolLabel(toolName: string): string {
  return toolName === UNNAMED_TOOL ? "Unnamed tool" : toolName;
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
function httpParts(op: OperationView): string[] {
  const head = methodTarget(op.method, op.target);
  const host = hostPort(op.host, op.port);
  if (head === "" && host === null) return ["HTTP"];
  const status = op.statusCode === null ? "" : String(op.statusCode);
  return [head, host ?? "", status];
}

/**
 * The line of an operation, parts joined by ` · `: `POST /customers/1003 · api.example.com · 201 ·
 * 120 ms`, `UPDATE client.orders · postgresql · 12 ms`, `resources/read · files-mcp · file:///a.pdf`. A
 * part the span did not report is left out.
 */
export function operationText(op: OperationView): string {
  const parts: string[] = [];
  if (op.protocol === "http") {
    parts.push(...httpParts(op));
  } else if (op.protocol === "db") {
    const head = methodTarget(op.method, op.target);
    parts.push(head === "" ? "Database" : head, op.system ?? "");
  } else {
    parts.push(op.method ?? "MCP", op.serverName ?? "", op.target ?? "");
  }
  if (op.durationMs !== null) parts.push(formatMs(op.durationMs));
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
