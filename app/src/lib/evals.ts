/** The Evals section of an environment. */
import type { Permissions } from "#shared/access";
import { EVALS_SETTINGS_NAV, projectPath } from "@/lib/nav";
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

/** A tab of the evals settings of a project. */
export type EvalsSettingsTab = "fields" | "judge-prompts" | "model-connections";

/** The tabs of the evals settings, each listed only for a role that may read what it shows. */
export const EVALS_SETTINGS_TABS: readonly {
  id: EvalsSettingsTab;
  label: string;
  permission: Permissions;
}[] = [
  { id: "fields", label: "Fields", permission: { score: ["read"] } },
  {
    id: "judge-prompts",
    label: "Judge prompts",
    permission: { evaluator: ["read"] },
  },
  {
    id: "model-connections",
    label: "Model connections",
    permission: { llmConnection: ["read"] },
  },
];

/** Address of a tab of the evals settings; the first tab is the address of the page itself. */
export function evalsSettingsPath(
  projectId: string,
  tab: EvalsSettingsTab = "fields",
): string {
  const base = projectPath(projectId, EVALS_SETTINGS_NAV.segment);
  return tab === "fields" ? base : `${base}/${tab}`;
}
