/** The spans of one turn for the timeline panel: the subtree of the turn's root span, with its depth. */
import { spanTimeline, type Timeline } from "@/lib/span-timeline";
import type { TraceSpanSummary as SpanSummary } from "@/generated/api/types.gen";

/** A span of the turn with its depth under the turn's root span (the root is 0). */
export interface TurnSpan extends SpanSummary {
  depth: number;
}

/**
 * The root span and every span below it, with depths. A trace can hold more than one turn, so spans
 * outside the subtree are left out. When the root is not among the spans (a trace cut at its span
 * limit) every span of the trace is returned at depth 0.
 */
export function turnSpans(
  spans: SpanSummary[],
  rootSpanId: string,
): TurnSpan[] {
  const children = new Map<string, SpanSummary[]>();
  for (const s of spans) {
    if (s.parentSpanId === null || s.parentSpanId === s.spanId) continue;
    const list = children.get(s.parentSpanId) ?? [];
    list.push(s);
    children.set(s.parentSpanId, list);
  }
  const root = spans.find((s) => s.spanId === rootSpanId);
  if (root === undefined) return spans.map((s) => ({ ...s, depth: 0 }));
  const out: TurnSpan[] = [];
  const seen = new Set<string>();
  const walk = (s: SpanSummary, depth: number): void => {
    if (seen.has(s.spanRef)) return;
    seen.add(s.spanRef);
    out.push({ ...s, depth });
    const below = [...(children.get(s.spanId) ?? [])].sort((a, b) =>
      (a.startedAt ?? "").localeCompare(b.startedAt ?? ""),
    );
    for (const c of below) walk(c, depth + 1);
  };
  walk(root, 0);
  return out;
}

/** The timeline of the turn's spans, in tree order (parents before children, siblings by start). */
export function turnTimeline(spans: TurnSpan[]): Timeline<TurnSpan> {
  const timeline = spanTimeline(spans);
  const order = new Map(spans.map((s, i) => [s.spanRef, i]));
  timeline.rows.sort(
    (a, b) =>
      (order.get(a.span.spanRef) ?? 0) - (order.get(b.span.spanRef) ?? 0),
  );
  return timeline;
}
