import { useQuery } from "@tanstack/vue-query";
import { computed, type MaybeRefOrGetter, toValue } from "vue";
import { MAX_TRACE_WINDOW_MS } from "#shared/trace-read";
import { errorStatus } from "@/lib/errors";
import { getTurnText, listSpans } from "@/generated/api/sdk.gen";
import type {
  AnalyticsTurnText,
  TraceSpanSummary,
} from "@/generated/api/types.gen";

const DAY_MS = 86_400_000;
/** Pages of spans read of a trace, spans tried as its turn, and spans tried as a further turn. */
const MAX_SPAN_PAGES = 5;
const MAX_TRIES = 25;
const MAX_FURTHER_TRIES = 25;

/** A turn of a trace with its texts: the only one, or one of several. */
export interface TraceTurn {
  text: AnalyticsTurnText | null;
  /** Ref of the turn found. */
  ref: string | null;
  /** The spans of the trace by span id: the calls of the turn take their name and state from them. */
  spans: Map<string, TraceSpanSummary>;
  /** Spans tried when no turn was found. */
  tried: number;
  /** Whether the trace has turns besides the one shown; `unknown` when not every span could be tried. */
  further: "yes" | "no" | "unknown";
}

/** Outermost first, then in time order: the turn of a trace is its outermost span that is one. */
function outermostFirst(spans: readonly TraceSpanSummary[]) {
  const byId = new Map(spans.map((s) => [s.spanId, s]));
  const depth = (s: TraceSpanSummary): number => {
    let d = 0;
    let parent = s.parentSpanId;
    while (parent !== null && d < spans.length) {
      const above = byId.get(parent);
      if (above === undefined) break;
      d += 1;
      parent = above.parentSpanId;
    }
    return d;
  };
  return spans
    .map((s) => ({ s, d: depth(s) }))
    .sort(
      (a, b) =>
        a.d - b.d ||
        (a.s.startedAt ?? "").localeCompare(b.s.startedAt ?? "") ||
        a.s.spanId.localeCompare(b.s.spanId),
    )
    .map((x) => x.s);
}

async function spansOf(
  environmentId: string,
  traceId: string,
  signal: AbortSignal,
): Promise<{ spans: TraceSpanSummary[]; cut: boolean }> {
  const now = Date.now();
  const window = {
    from: new Date(now - MAX_TRACE_WINDOW_MS + DAY_MS).toISOString(),
    to: new Date(now + DAY_MS / 2).toISOString(),
  };
  const spans: TraceSpanSummary[] = [];
  let cursor: string | undefined;
  for (let page = 0; page < MAX_SPAN_PAGES; page++) {
    const { data } = await listSpans({
      path: { environmentId },
      query: {
        ...window,
        traceId,
        sort: "oldest",
        limit: 100,
        ...(cursor === undefined ? {} : { cursor }),
      },
      signal,
      throwOnError: true,
    });
    spans.push(...data.items);
    cursor = data.nextCursor ?? undefined;
    if (cursor === undefined) break;
  }
  return { spans, cut: cursor !== undefined };
}

/** True when `below` hangs from `above` at any depth. */
function hangsFrom(
  below: TraceSpanSummary,
  above: TraceSpanSummary,
  byId: ReadonlyMap<string, TraceSpanSummary>,
): boolean {
  let parent = below.parentSpanId;
  for (let hop = 0; parent !== null && hop < byId.size; hop++) {
    if (parent === above.spanId) return true;
    parent = byId.get(parent)?.parentSpanId ?? null;
  }
  return false;
}

/** The text of the turn that `span` is, or null when it is not a turn. */
async function textOf(
  environmentId: string,
  span: TraceSpanSummary,
  signal: AbortSignal,
): Promise<AnalyticsTurnText | null> {
  try {
    const { data } = await getTurnText({
      path: { environmentId, turnRef: `${span.traceId}-${span.spanId}` },
      signal,
      throwOnError: true,
    });
    return data;
  } catch (e) {
    if (errorStatus(e) === 404) return null;
    throw e;
  }
}

async function readTurn(
  environmentId: string,
  traceId: string,
  signal: AbortSignal,
): Promise<TraceTurn> {
  const read = await spansOf(environmentId, traceId, signal);
  const spans = new Map(read.spans.map((s) => [s.spanId, s]));
  // Spans named like an agent are tried first: a turn under outer spans is one of them more often than not.
  const ordered = outermostFirst(read.spans);
  const likely = [
    ...ordered.filter((s) => /agent/i.test(s.name)),
    ...ordered.filter((s) => !/agent/i.test(s.name)),
  ];
  const failed = new Set<string>();
  for (const span of likely.slice(0, MAX_TRIES)) {
    const text = await textOf(environmentId, span, signal);
    if (text === null) {
      failed.add(span.spanId);
      continue;
    }
    // Another turn can only be a span that neither holds this one nor is inside it.
    const others = likely.filter(
      (o) =>
        o !== span &&
        !failed.has(o.spanId) &&
        !hangsFrom(o, span, spans) &&
        !hangsFrom(span, o, spans),
    );
    let further: TraceTurn["further"] =
      read.cut || others.length > MAX_FURTHER_TRIES ? "unknown" : "no";
    for (const other of others.slice(0, MAX_FURTHER_TRIES)) {
      if ((await textOf(environmentId, other, signal)) !== null) {
        further = "yes";
        break;
      }
    }
    const ref = `${traceId}-${span.spanId}`;
    return { text, ref, spans, tried: failed.size, further };
  }
  return { text: null, ref: null, spans, tried: failed.size, further: "no" };
}

/**
 * The texts of the turn of a trace, read without any score: `getTurn` and `getTrace` answer the scores of
 * everybody, so this finds the turn among the spans of the trace and reads its text alone.
 */
export function useTraceTurn(
  environmentId: string,
  traceId: MaybeRefOrGetter<string>,
) {
  return useQuery(
    computed(() => {
      const id = toValue(traceId);
      return {
        queryKey: ["trace-turn", environmentId, id],
        queryFn: ({ signal }: { signal: AbortSignal }) =>
          readTurn(environmentId, id, signal),
        staleTime: 5 * 60_000,
      };
    }),
  );
}
