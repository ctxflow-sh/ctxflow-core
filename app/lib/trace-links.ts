/** Links from any item to the trace explorer: one place builds the path and the span anchor. */
import type { SpanLink } from "#shared/trace-read";

/** Path builder of a view of the environment (`useEnvPathOf`, `view.pathOf`). */
export type PathOf = (segment: string) => string;

/** The trace explorer page of a trace (hashed ref). */
export function traceTo(pathOf: PathOf, traceRef: string): string {
  return pathOf(`traces/${traceRef}`);
}

/** The exact received span in the trace explorer: the trace page with the span selected. */
export function spanTo(
  pathOf: PathOf,
  link: SpanLink,
): { path: string; hash: string } {
  return {
    path: traceTo(pathOf, link.traceRef),
    hash: `#span-${link.spanRef}`,
  };
}
