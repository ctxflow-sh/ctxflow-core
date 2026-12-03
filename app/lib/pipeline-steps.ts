/**
 * Helpers of the steps of a run (7-3): the tree by `parentSpanRef` and the words for the counts of
 * artifacts a step took and made. Pure; the page owns the data.
 */
import type { ArtifactCount, StepView } from "#shared/pipelines";

/** Levels of nesting drawn; deeper steps stay flat at the last level. */
const MAX_STEP_LEVELS = 4;

export interface StepRow {
  step: StepView;
  /** Nesting level, 0 at the top, at most `MAX_STEP_LEVELS - 1`. */
  level: number;
  /** The step runs inside another one. */
  nested: boolean;
}

/** Steps depth first: a step, then the steps that run inside it, each level by start time. */
export function stepRows(steps: readonly StepView[]): StepRow[] {
  const key = (traceId: string, span: string): string => `${traceId}:${span}`;
  const present = new Set(steps.map((s) => key(s.traceId, s.spanId)));
  const children = new Map<string, StepView[]>();
  const top: StepView[] = [];
  for (const s of steps) {
    const parent =
      s.parentSpanRef === null ? null : key(s.traceId, s.parentSpanRef);
    if (parent === null || !present.has(parent)) top.push(s);
    else children.set(parent, [...(children.get(parent) ?? []), s]);
  }
  const rows: StepRow[] = [];
  const visit = (s: StepView, depth: number): void => {
    rows.push({
      step: s,
      level: Math.min(depth, MAX_STEP_LEVELS - 1),
      nested: depth > 0,
    });
    for (const c of children.get(key(s.traceId, s.spanId)) ?? []) {
      visit(c, depth + 1);
    }
  };
  for (const s of top) visit(s, 0);
  return rows;
}

function plural(n: number, word: string): string {
  return n === 1 || word.endsWith("s") ? word : `${word}s`;
}

/** `3 chunks, 1 document`; `""` for none. The kind `""` is a plain value. */
export function countsText(counts: readonly ArtifactCount[]): string {
  return counts
    .filter((c) => c.count > 0)
    .map(
      (c) => `${c.count} ${plural(c.count, c.kind === "" ? "value" : c.kind)}`,
    )
    .join(", ");
}
