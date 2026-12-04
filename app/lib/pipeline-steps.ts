/**
 * Helpers of the steps of a run (7-3): how they group for the view selector and the words for the counts of
 * artifacts a step took and made. Pure; the page owns the data.
 */
import type { ArtifactCount, StepView } from "#shared/pipelines";

/** How the steps of a run are listed: one row per step name, per worker, or all by start time. */
export const STEP_VIEWS = ["name", "worker", "time"] as const;
export type StepsView = (typeof STEP_VIEWS)[number];

/** The steps of one group: they keep the order of the run (start time). */
export interface StepGroup {
  /** Step name or worker (`service.name`); `""` for steps with no worker. */
  key: string;
  steps: StepView[];
  /** Failed and no later attempt took over. */
  failed: number;
  /** Failed and a later attempt took over. */
  retried: number;
}

/** The steps grouped by name or by worker, in the order of each group's first step. */
export function groupSteps(
  steps: readonly StepView[],
  by: Exclude<StepsView, "time">,
): StepGroup[] {
  const groups = new Map<string, StepGroup>();
  for (const s of steps) {
    const key = by === "name" ? s.name : (s.serviceName ?? "");
    const group = groups.get(key) ?? { key, steps: [], failed: 0, retried: 0 };
    group.steps.push(s);
    if (s.status === "failed") {
      if (s.superseded) group.retried += 1;
      else group.failed += 1;
    }
    groups.set(key, group);
  }
  return [...groups.values()];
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
