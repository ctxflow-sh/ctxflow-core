import type { TraceSpanLink as SpanLink } from "@/generated/api/types.gen";
/** Links from any item to the trace explorer: one place builds the path and the trace/span query. */

/** What "Observed" means on a trace: its figures are those of the spans ctxflow has received so far. */
export const OBSERVED_HINT =
  "Seen by ctxflow: the span count, errors and duration come from the spans received so far (earliest start to latest end). A trace that is still arriving can grow.";

/** Path builder of a view of the environment (`useEnvPathOf`, `view.pathOf`). */
export type PathOf = (segment: string) => string;

/** A router location of the trace explorer with a trace (and optionally a span) open in its split. */
interface TraceLocation {
  path: string;
  query: { trace: string; span?: string };
}

/** The trace explorer with one trace open (hashed ref), and its span selected when given. */
export function traceTo(
  pathOf: PathOf,
  traceRef: string,
  spanRef?: string,
): TraceLocation {
  return {
    path: pathOf("traces"),
    query:
      spanRef === undefined
        ? { trace: traceRef }
        : { trace: traceRef, span: spanRef },
  };
}

/** A router location of the ledger viewer with one event open. */
interface LedgerLocation {
  path: string;
  query: { seq: string };
}

/** The ledger viewer with the event of this seq open (a ledger seq, never a turn position). */
export function ledgerTo(
  pathOf: PathOf,
  target: { seq: number },
): LedgerLocation {
  return { path: pathOf("ledger"), query: { seq: String(target.seq) } };
}

/** The exact received span in the trace explorer: its trace open with the span selected. */
export function spanTo(
  pathOf: PathOf,
  link: Pick<SpanLink, "traceRef" | "spanRef">,
): TraceLocation {
  return traceTo(pathOf, link.traceRef, link.spanRef);
}

/**
 * A turn in the Detail view, with the lineage panel on an item when one is given (`call` is the span ref of
 * the call that delivered it). A turn of a conversation is addressed inside it, a lone turn by itself.
 */
export function turnDetailTo(
  pathOf: PathOf,
  turn: { turnRef: string; conversationRef: string | null },
  item?: { call: string; rank: number },
): { path: string; query: Record<string, string> } {
  const panel: Record<string, string> =
    item === undefined
      ? {}
      : { panel: "lineage", item: `${item.call}:${item.rank}` };
  return turn.conversationRef === null
    ? { path: pathOf(`turns/${turn.turnRef}`), query: panel }
    : {
        path: pathOf(`conversations/${turn.conversationRef}`),
        query: { view: "detail", turn: turn.turnRef, ...panel },
      };
}

/** The page of a record; `source` is empty for a record with no data source. */
export function recordTo(
  pathOf: PathOf,
  record: { source: string; id: string },
): { path: string; query: { source: string; id: string } } {
  return {
    path: pathOf("records/detail"),
    query: { source: record.source, id: record.id },
  };
}
