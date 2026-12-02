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
  /** OTLP span kind (1 INTERNAL, 2 SERVER, 3 CLIENT...); absent when the caller does not know it. */
  kind?: number;
  /** Exact start in epoch nanoseconds; when absent the date (milliseconds) is used. */
  startNs?: bigint;
  /** Exact end in epoch nanoseconds; when absent the date (milliseconds) is used. */
  endNs?: bigint;
  /**
   * Set when a dialect adapter (not the client call one) reads the span: `model` for a GenAI
   * inference or embeddings call, `mcp` for the client side of an MCP call, `other` for any
   * other dialect span (tool, agent, retrieval, the server side of an MCP call...).
   * `dedup` uses it to find the nearest dialect ancestor of an HTTP call (6-2 R2).
   */
  dialect?: "model" | "mcp" | "other";
  /** Valid `graphql.operation.type` of the span itself (6-2 C-E). */
  graphqlType?: "query" | "mutation" | "subscription";
}

/** Closed time interval in epoch microseconds (a safe integer: 1.7e15 < 9e15). */
export interface Interval {
  start: number;
  end: number;
}

/** Epoch microseconds of a date. */
const MICROS_PER_MS = 1000;

/** Interval of two optional dates; undefined when either is missing. */
export function intervalOf(start?: Date, end?: Date): Interval | undefined {
  if (start === undefined || end === undefined) return undefined;
  return {
    start: start.getTime() * MICROS_PER_MS,
    end: end.getTime() * MICROS_PER_MS,
  };
}

/** Interval of a span: the nanoseconds when known, else the dates. */
function spanInterval(span: SpanInfo): Interval {
  return {
    start:
      span.startNs === undefined
        ? span.startedAt.getTime() * MICROS_PER_MS
        : Number(span.startNs / 1000n),
    end:
      span.endNs === undefined
        ? span.endedAt.getTime() * MICROS_PER_MS
        : Number(span.endNs / 1000n),
  };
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
  private readonly intervals = new Map<string, Interval>();
  private order: Map<string, { tin: number; tout: number }> | undefined;

  constructor(spans: readonly SpanInfo[]) {
    for (const s of spans) {
      this.spans.set(s.spanId, s);
      this.parents.set(s.spanId, s.parentSpanId);
    }
  }

  /** Facts of a span of the trace; undefined for an unknown span. */
  info(spanId: string): SpanInfo | undefined {
    return this.spans.get(spanId);
  }

  /** Ids of every span of the trace. */
  spanIds(): IterableIterator<string> {
    return this.spans.keys();
  }

  /** Time interval of a span of the trace; undefined for an unknown span. */
  interval(spanId: string): Interval | undefined {
    const known = this.intervals.get(spanId);
    if (known !== undefined) return known;
    const span = this.spans.get(spanId);
    if (span === undefined) return undefined;
    const iv = spanInterval(span);
    this.intervals.set(spanId, iv);
    return iv;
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

  /** Nearest ancestor of a span for which `test` holds, or undefined. Walks upwards, no copy. */
  findAncestor(
    spanId: string,
    test: (ancestor: string) => boolean,
  ): string | undefined {
    let cur = this.parentOf(spanId);
    for (
      let steps = 0;
      cur !== undefined && steps < this.parents.size;
      steps++
    ) {
      if (test(cur)) return cur;
      cur = this.parentOf(cur);
    }
    return undefined;
  }

  /** Children of every span of the trace, and the spans without a parent in it. */
  private forest(): { children: Map<string, string[]>; roots: string[] } {
    const children = new Map<string, string[]>();
    const roots: string[] = [];
    for (const id of this.parents.keys()) {
      const parent = this.parentOf(id);
      if (parent === undefined) {
        roots.push(id);
        continue;
      }
      const list = children.get(parent);
      if (list === undefined) children.set(parent, [id]);
      else list.push(id);
    }
    return { children, roots };
  }

  /** Entry and exit counters of a depth-first walk of the forest (built once, no recursion). */
  private visitOrder(): Map<string, { tin: number; tout: number }> {
    if (this.order !== undefined) return this.order;
    const { children, roots } = this.forest();
    const order = new Map<string, { tin: number; tout: number }>();
    let clock = 0;
    const enter = (id: string): { id: string; next: number } => {
      order.set(id, { tin: clock++, tout: 0 });
      return { id, next: 0 };
    };
    for (const root of roots) {
      const stack = [enter(root)];
      for (let top = stack.at(-1); top !== undefined; top = stack.at(-1)) {
        const child = children.get(top.id)?.[top.next++];
        if (child !== undefined) {
          stack.push(enter(child));
          continue;
        }
        const entry = order.get(top.id);
        if (entry !== undefined) entry.tout = clock++;
        stack.pop();
      }
    }
    this.order = order;
    return order;
  }

  /** True when `ancestor` is a strict ancestor of `span`; constant time. */
  isAncestor(ancestor: string, span: string): boolean {
    const order = this.visitOrder();
    const a = order.get(ancestor);
    const s = order.get(span);
    return (
      a !== undefined && s !== undefined && a.tin < s.tin && s.tout < a.tout
    );
  }

  /** Number of ancestors in the trace: 0 for a root. */
  depth(spanId: string): number {
    const known = this.depths.get(spanId);
    if (known !== undefined) return known;
    const path = [spanId];
    let lastDepth = 0;
    for (
      let cur = this.parentOf(spanId);
      cur !== undefined && path.length <= this.parents.size;
      cur = this.parentOf(cur)
    ) {
      const seen = this.depths.get(cur);
      if (seen !== undefined) {
        lastDepth = seen + 1;
        break;
      }
      path.push(cur);
    }
    path.forEach((id, k) =>
      this.depths.set(id, lastDepth + path.length - 1 - k),
    );
    return this.depths.get(spanId) ?? 0;
  }

  /**
   * The earliest span without a parent in the trace (ties by span id); when every span has one
   * (a cycle), the earliest span.
   */
  root(): SpanInfo | undefined {
    const all = [...this.spans.values()];
    const roots = all.filter((s) => this.parentOf(s.spanId) === undefined);
    const key = (s: SpanInfo): [number, string] => [
      spanInterval(s).start,
      s.spanId,
    ];
    const earlier = (a: SpanInfo, b: SpanInfo): SpanInfo => {
      const [[sa, ia], [sb, ib]] = [key(a), key(b)];
      return sa < sb || (sa === sb && ia < ib) ? a : b;
    };
    return (roots.length > 0 ? roots : all).reduce<SpanInfo | undefined>(
      (best, s) => (best === undefined ? s : earlier(best, s)),
      undefined,
    );
  }
}
