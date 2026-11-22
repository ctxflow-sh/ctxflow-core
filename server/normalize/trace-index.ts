/**
 * Shape of one trace as the `dedup` stage sees it: the parent links of every span (also those no
 * adapter described) and time intervals. Pure helpers, no I/O.
 */

/** Facts of one span of a trace, whatever adapters said about it. */
export interface SpanInfo {
  spanId: string;
  /** Empty for a root span. */
  parentSpanId: string;
  startedAt: Date;
  endedAt: Date;
}

/** Closed time interval in epoch milliseconds. */
export interface Interval {
  start: number;
  end: number;
}

/** Interval of two optional dates; undefined when either is missing. */
export function intervalOf(start?: Date, end?: Date): Interval | undefined {
  if (start === undefined || end === undefined) return undefined;
  return { start: start.getTime(), end: end.getTime() };
}

/** Smallest interval that holds every interval of the list; undefined for an empty list. */
export function hull(
  items: readonly (Interval | undefined)[],
): Interval | undefined {
  let out: Interval | undefined;
  for (const i of items) {
    if (i === undefined) continue;
    out =
      out === undefined
        ? i
        : {
            start: Math.min(out.start, i.start),
            end: Math.max(out.end, i.end),
          };
  }
  return out;
}

/**
 * Overlap of two intervals as intersection over union, in (0, 1]; 0 when they do not touch or
 * one is unknown. Two identical zero-length intervals count as 1.
 */
export function overlap(a?: Interval, b?: Interval): number {
  if (a === undefined || b === undefined) return 0;
  const inter = Math.min(a.end, b.end) - Math.max(a.start, b.start);
  if (inter < 0) return 0;
  const union = Math.max(a.end, b.end) - Math.min(a.start, b.start);
  return union === 0 ? 1 : Math.max(inter / union, Number.EPSILON);
}

/** Parent links of the spans of one trace. */
export class SpanIndex {
  private readonly parents = new Map<string, string>();
  private readonly spans = new Map<string, SpanInfo>();
  private readonly depths = new Map<string, number>();

  constructor(spans: readonly SpanInfo[]) {
    for (const s of spans) {
      this.spans.set(s.spanId, s);
      this.parents.set(s.spanId, s.parentSpanId);
    }
  }

  /** Parent span id that exists in the trace; undefined for a root or an orphan. */
  parentOf(spanId: string): string | undefined {
    const parent = this.parents.get(spanId);
    return parent !== undefined && this.parents.has(parent)
      ? parent
      : undefined;
  }

  /** Ancestors of a span, nearest first. Bounded by the number of spans, so a cycle ends. */
  ancestors(spanId: string): string[] {
    const out: string[] = [];
    let cur = this.parentOf(spanId);
    while (cur !== undefined && out.length < this.parents.size) {
      out.push(cur);
      cur = this.parentOf(cur);
    }
    return out;
  }

  /** True when `ancestor` is a strict ancestor of `span`. */
  isAncestor(ancestor: string, span: string): boolean {
    return this.ancestors(span).includes(ancestor);
  }

  /** Number of ancestors in the trace: 0 for a root. */
  depth(spanId: string): number {
    const known = this.depths.get(spanId);
    if (known !== undefined) return known;
    const d = this.ancestors(spanId).length;
    this.depths.set(spanId, d);
    return d;
  }

  /** The earliest span without a parent in the trace (ties by span id). */
  root(): SpanInfo | undefined {
    let best: SpanInfo | undefined;
    for (const s of this.spans.values()) {
      if (this.parentOf(s.spanId) !== undefined) continue;
      if (
        best === undefined ||
        s.startedAt < best.startedAt ||
        (s.startedAt.getTime() === best.startedAt.getTime() &&
          s.spanId < best.spanId)
      ) {
        best = s;
      }
    }
    return best;
  }
}
