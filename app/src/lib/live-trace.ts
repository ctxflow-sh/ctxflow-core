/**
 * Rows of the live trace panel: the spans of a trace or the steps of a pipeline run, as an indented
 * tree with their timing for the waterfall, plus the session list of followed traces and runs.
 */
import { z } from "zod";
import type { PipelineRunDetail } from "#shared/pipelines";
import type { SpanSummary } from "#shared/trace-read";
import { formatSpan } from "@/lib/format";

/** What a span does, for its tag. */
export type LiveSpanKind =
  "agent" | "tool" | "mcp" | "retrieval" | "llm" | "step" | "span";

/** What the panel follows: a trace by its OTel id, or a pipeline run by its ref. */
export type LiveTarget =
  { kind: "trace"; traceId: string } | { kind: "pipeline"; runRef: string };

export interface LiveRow {
  /** OTel span id: unique in the list. */
  id: string;
  /** Hashed span ref (names the span in the turn views); null for a pipeline step. */
  spanRef: string | null;
  name: string;
  kind: LiveSpanKind;
  /** Nesting level, 0 for a root. */
  depth: number;
  /** `340 ms`; null while the span has no end. */
  duration: string | null;
  /** Start and end as epoch milliseconds, for the waterfall; null when missing (end: still open). */
  startMs: number | null;
  endMs: number | null;
  /** A short line of what the span is: its service and scope, or its status. */
  detail: string;
  failed: boolean;
  /** Label and value pairs shown when the row is selected; empty values are left out. */
  facts: ReadonlyArray<readonly [label: string, value: string]>;
}

/** Epoch milliseconds of an ISO 8601 time; null when missing or invalid. */
function msOf(iso: string | null): number | null {
  if (iso === null) return null;
  const ms = new Date(iso).getTime();
  return Number.isNaN(ms) ? null : ms;
}

interface Node {
  id: string;
  spanRef: string | null;
  parentId: string | null;
  name: string;
  startedAt: string;
  endedAt: string | null;
  detail: string;
  failed: boolean;
  facts: LiveRow["facts"];
}

/** Tag of a span, from its name (the list reads no attributes): `invoke_agent x`, `execute_tool y`, `retrieve`, `chat gpt`. */
function spanKindOf(name: string): LiveSpanKind {
  const n = name.toLowerCase();
  if (/agent/.test(n)) return "agent";
  // A tool call other than the agent's own document search goes through an MCP server.
  const tool = /^execute_tool\s+(\S+)/.exec(n)?.[1];
  if (tool !== undefined) return tool === "search_docs" ? "tool" : "mcp";
  if (/tool|mcp/.test(n)) return "tool";
  if (/retriev|search|rerank|embed|vector/.test(n)) return "retrieval";
  if (/chat|llm|completion|generat|model/.test(n)) return "llm";
  return "span";
}

/** Orders nodes as a tree, children by start time; a node whose parent is not stored yet is a root. */
function toRows(
  nodes: readonly Node[],
  kindOf: (name: string) => LiveSpanKind = spanKindOf,
): LiveRow[] {
  const ids = new Set(nodes.map((n) => n.id));
  const children = new Map<string | null, Node[]>();
  for (const node of nodes) {
    const key =
      node.parentId !== null && ids.has(node.parentId) ? node.parentId : null;
    children.set(key, [...(children.get(key) ?? []), node]);
  }
  const rows: LiveRow[] = [];
  // Recorded data is untrusted: a repeated span id or a parent cycle must not loop or repeat rows.
  const seen = new Set<string>();
  const visit = (parent: string | null, depth: number): void => {
    const level = [...(children.get(parent) ?? [])].sort((a, b) =>
      a.startedAt.localeCompare(b.startedAt),
    );
    for (const node of level) {
      if (seen.has(node.id)) continue;
      seen.add(node.id);
      rows.push({
        id: node.id,
        spanRef: node.spanRef,
        name: node.name,
        kind: kindOf(node.name),
        depth,
        duration: formatSpan(node.startedAt, node.endedAt),
        startMs: msOf(node.startedAt),
        endMs: msOf(node.endedAt),
        detail: node.detail,
        failed: node.failed,
        facts: node.facts.filter(([, value]) => value !== ""),
      });
      visit(node.id, depth + 1);
    }
  };
  visit(null, 0);
  return rows;
}

function detailOf(parts: readonly (string | null)[]): string {
  return parts.filter((p): p is string => p !== null && p !== "").join(" · ");
}

/** The spans of a trace as rows. */
export function traceRows(spans: readonly SpanSummary[]): LiveRow[] {
  return toRows(
    spans.map((s) => ({
      id: s.spanId,
      spanRef: s.spanRef,
      parentId: s.parentSpanId,
      name: s.name,
      startedAt: s.startedAt ?? s.receivedAt,
      endedAt: s.endedAt,
      detail: detailOf([s.serviceName, s.scopeName, s.status]),
      failed: s.status.toLowerCase() === "error",
      facts: [
        ["Service", s.serviceName ?? ""],
        ["Scope", s.scopeName ?? ""],
        ["Status", s.status],
        ["Span kind", s.kind],
        ["Started", s.startedAt ?? ""],
        ["Ended", s.endedAt ?? ""],
        ["Span id", s.spanId],
      ],
    })),
  );
}

/** The steps of a pipeline run as rows. */
export function pipelineRows(steps: PipelineRunDetail["steps"]): LiveRow[] {
  return toRows(
    steps.map((s) => ({
      id: s.spanId,
      spanRef: null,
      parentId: s.parentSpanRef,
      name: s.name,
      startedAt: s.startedAt,
      endedAt: s.endedAt,
      detail: detailOf([
        s.serviceName,
        s.attempt === null ? null : `attempt ${s.attempt}`,
        s.status,
      ]),
      failed: s.status === "failed",
      facts: [
        ["Service", s.serviceName ?? ""],
        ["Attempt", s.attempt === null ? "" : String(s.attempt)],
        ["Status", s.status],
        ["Started", s.startedAt],
        ["Ended", s.endedAt ?? ""],
        ["Span id", s.spanId],
      ],
    })),
    () => "step",
  );
}

/** Extent of a set of rows on the time axis: start and length in ms (open spans count up to the latest known time). */
export function waterfallExtent(rows: readonly LiveRow[]): {
  start: number;
  total: number;
} {
  let start = Infinity;
  let end = -Infinity;
  for (const row of rows) {
    if (row.startMs === null) continue;
    start = Math.min(start, row.startMs);
    end = Math.max(end, row.endMs ?? row.startMs);
  }
  return start === Infinity
    ? { start: 0, total: 0 }
    : { start, total: Math.max(end - start, 1) };
}

/** `340 ms`, `1.2 s`, `2 min 5 s` from milliseconds. */
export function formatMs(ms: number): string {
  if (ms < 1000) return `${Math.round(ms)} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`;
  const s = Math.round(ms / 1000);
  return `${Math.floor(s / 60)} min ${s % 60} s`;
}

/** One trace or pipeline run followed in this browser session. */
const sessionEntrySchema = z.object({
  kind: z.enum(["trace", "pipeline"]),
  /** Trace id (OTel) or run ref. */
  id: z.string().min(1),
  /** Epoch ms when the panel first saw it. */
  startedAt: z.number(),
  /** 1-based number among the session entries of the same kind. */
  seq: z.number().int().positive(),
});
export type SessionEntry = z.infer<typeof sessionEntrySchema>;

/** Most entries a session keeps; the oldest drop first. */
const SESSION_MAX = 50;

/** Stable key of an entry in lists and test ids' scope. */
export function entryKey(entry: Pick<SessionEntry, "kind" | "id">): string {
  return `${entry.kind}:${entry.id}`;
}

/** `sessionStorage` key of the list of a project and environment. */
export function sessionStorageKey(
  projectId: string,
  environmentId: string,
): string {
  return `ctxflow:trace-explorer:${projectId}:${environmentId}`;
}

/** Entries stored under `key`, newest first; anything unreadable is "no entries". */
export function loadSession(storage: Storage, key: string): SessionEntry[] {
  try {
    const raw = storage.getItem(key);
    if (raw === null) return [];
    const parsed = z.array(sessionEntrySchema).safeParse(JSON.parse(raw));
    return parsed.success ? parsed.data.slice(0, SESSION_MAX) : [];
  } catch {
    return [];
  }
}

/** Stores the entries; a full or blocked storage is ignored (the list lives on in memory). */
export function saveSession(
  storage: Storage,
  key: string,
  entries: readonly SessionEntry[],
): void {
  try {
    if (entries.length === 0) storage.removeItem(key);
    else storage.setItem(key, JSON.stringify(entries));
  } catch {
    /* Storage is only a convenience. */
  }
}

/** The list with `target` first; a target already in the list is returned unchanged. */
export function withTarget(
  entries: readonly SessionEntry[],
  target: LiveTarget,
  now: number,
): SessionEntry[] {
  const id = target.kind === "trace" ? target.traceId : target.runRef;
  if (entries.some((e) => e.kind === target.kind && e.id === id))
    return [...entries];
  const seq =
    entries.reduce(
      (n, e) => (e.kind === target.kind ? Math.max(n, e.seq) : n),
      0,
    ) + 1;
  return [{ kind: target.kind, id, startedAt: now, seq }, ...entries].slice(
    0,
    SESSION_MAX,
  );
}

/** A span picked in the waterfall, with what the detail needs to read its turn. */
export interface LiveSelection {
  kind: LiveTarget["kind"];
  row: LiveRow;
  /** Ref of the turn the span belongs to; null when none. */
  turnRef: string | null;
  /** The span is the root of that turn. */
  isTurnRoot: boolean;
}

/** What an entry tells the header counters. */
export interface EntryStats {
  spans: number;
  /** Tool calls: from the turn when it is read, else counted from the spans. */
  tools: number;
  /** Chunks the turn retrieved; 0 until the turn is read. */
  chunks: number;
  /** Tokens in and out of the turn; 0 until the turn is read. */
  tokens: number;
  /** The entry is still polling for spans. */
  receiving: boolean;
}
