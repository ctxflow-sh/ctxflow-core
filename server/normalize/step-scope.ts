/**
 * Step scopes of a trace (ADR-019 rule 14, 7-2b): a span belongs to the scope of the nearest step
 * span above it (itself included), or to the outer scope when no step encloses it. Pure, on the span
 * tree. `dedup` cuts each step's subtree as a scope and decides the turns inside it; whatever is
 * outside any step goes through the code of a trace without steps.
 */
import type { SpanIndex } from "./trace-index";
import type { StepDraft } from "../trace/types";

/** The step span a span runs in (itself when it is one); undefined for the outer scope. */
export type ScopeOf = (spanId: string) => string | undefined;

/** Scope function over the steps of a trace. */
export function stepScopeOf(
  stepSpans: ReadonlySet<string>,
  index: SpanIndex,
): ScopeOf {
  return (spanId) =>
    stepSpans.has(spanId)
      ? spanId
      : index.findAncestor(spanId, (a) => stepSpans.has(a));
}

/** The steps with the span of the nearest step above each one in the same trace (`step.parent_span_ref`). */
export function withStepParents(
  steps: readonly StepDraft[],
  index: SpanIndex,
): StepDraft[] {
  const spans = new Set(steps.map((s) => s.spanId));
  return steps.map((s) => {
    const parent = index.findAncestor(s.spanId, (a) => spans.has(a));
    return parent === undefined ? s : { ...s, parentSpanId: parent };
  });
}
