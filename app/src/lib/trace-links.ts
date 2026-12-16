/** Links from any item to the trace explorer: one place builds the path and the trace/span query. */
import type { SpanLink } from "#shared/trace-read";

/** Path builder of a view of the environment (`useEnvPathOf`, `view.pathOf`). */
export type PathOf = (segment: string) => string;

/** A router location of the trace explorer with a trace (and optionally a span) open in its split. */
export interface TraceLocation {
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

/** The exact received span in the trace explorer: its trace open with the span selected. */
export function spanTo(pathOf: PathOf, link: SpanLink): TraceLocation {
  return traceTo(pathOf, link.traceRef, link.spanRef);
}
