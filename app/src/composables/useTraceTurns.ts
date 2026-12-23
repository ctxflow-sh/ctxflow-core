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
/** Spans read of a trace, and spans tried as its turn: enough to reach the turn under a few outer spans. */
const MAX_SPAN_PAGES = 5;
const MAX_TRIES = 25;

/** The turn of a trace with its texts, and the names of its calls by span id. */
export interface TraceTurn {
  text: AnalyticsTurnText | null;
  names: Map<string, string>;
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
): Promise<TraceSpanSummary[]> {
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
  return spans;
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
        queryFn: async ({
          signal,
        }: {
          signal: AbortSignal;
        }): Promise<TraceTurn> => {
          const spans = await spansOf(environmentId, id, signal);
          const names = new Map(spans.map((s) => [s.spanId, s.name]));
          for (const span of outermostFirst(spans).slice(0, MAX_TRIES)) {
            try {
              const { data } = await getTurnText({
                path: { environmentId, turnRef: `${id}-${span.spanId}` },
                signal,
                throwOnError: true,
              });
              return { text: data, names };
            } catch (e) {
              // This span is not a turn.
              if (errorStatus(e) !== 404) throw e;
            }
          }
          return { text: null, names };
        },
      };
    }),
  );
}
