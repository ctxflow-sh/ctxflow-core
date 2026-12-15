/** Rows of the live trace panel: the spans of a trace or the steps of a pipeline run, as an indented tree. */
import type { PipelineRunDetail } from "#shared/pipelines";
import type { SpanSummary } from "#shared/trace-read";
import { formatSpan } from "@/lib/format";

/** What a span does, for its tag. */
export type LiveSpanKind = "agent" | "tool" | "retrieval" | "llm" | "span";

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
  /** A short line of what the span is: its service and scope, or its status. */
  detail: string;
  failed: boolean;
  /** Label and value pairs shown when the row is selected; empty values are left out. */
  facts: ReadonlyArray<readonly [label: string, value: string]>;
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
  if (/tool|mcp/.test(n)) return "tool";
  if (/retriev|search|rerank|embed|vector/.test(n)) return "retrieval";
  if (/chat|llm|completion|generat|model/.test(n)) return "llm";
  return "span";
}

/** Orders nodes as a tree, children by start time; a node whose parent is not stored yet is a root. */
function toRows(nodes: readonly Node[]): LiveRow[] {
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
        kind: spanKindOf(node.name),
        depth,
        duration: formatSpan(node.startedAt, node.endedAt),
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
  );
}
