/** The Evals section of an environment. */
import type { PathOf } from "@/lib/trace-links";

/** The tabs of the section, the same on each of its pages. */
export function evalsTabs(
  pathOf: PathOf,
): { id: string; label: string; to: string }[] {
  return [
    { id: "scores", label: "Scores", to: pathOf("evals") },
    { id: "evaluators", label: "Evaluators", to: pathOf("evals/evaluators") },
    { id: "queues", label: "Queues", to: pathOf("evals/queues") },
  ];
}
