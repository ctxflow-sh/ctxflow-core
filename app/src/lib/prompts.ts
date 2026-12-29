/** Shapes and copy of the prompt screens. */
import type {
  PromptsLiveBody as Live,
  PromptsPromptBody as Prompt,
  PromptsVariantBody as Variant,
} from "@/generated/api/types.gen";

/** Limits of the API, so that a form says them before it sends. */
export const PROMPT_NAME_PATTERN = /^[a-z0-9][a-z0-9._-]{0,127}$/;
const PROMPT_TEXT_MAX = 100_000;
export const PROMPT_LABEL_MAX = 500;

/** A variable is `{{name}}`, with optional spaces or tabs inside the braces. */
const VARIABLE = /\{\{[ \t]*([A-Za-z_]\w*)[ \t]*\}\}/g;

/** The distinct variable names of a text, in order of first use. */
export function variablesOf(text: string): string[] {
  return [...new Set([...text.matchAll(VARIABLE)].map((m) => m[1] ?? ""))];
}

/** A text as a text field holds it: one kind of line break. */
export function fieldText(text: string): string {
  return text.replace(/\r\n?/g, "\n");
}

/** Why a prompt text cannot be sent because of its length; empty when it can. */
export function textLengthProblem(text: string): string {
  return [...text].length > PROMPT_TEXT_MAX
    ? "A prompt has at most 100,000 characters."
    : "";
}

/** What a prompt has live in one environment. */
export function liveIn(
  prompt: Prompt | undefined,
  environmentId: string,
): Live | undefined {
  return prompt?.live.find((l) => l.environmentId === environmentId);
}

/** Variants in words: `v7`, or `v12 50% · v13 50%` for a split. */
export function variantsText(variants: readonly Variant[]): string {
  const [first] = variants;
  if (variants.length === 1 && first !== undefined) return `v${first.version}`;
  return variants.map((v) => `v${v.version} ${v.weight}%`).join(" · ");
}

/** The share of the traffic a version has live; 0 when it has none. */
export function shareOf(live: Live | undefined, version: number): number {
  return live?.variants.find((v) => v.version === version)?.weight ?? 0;
}

/** True when the newest version is newer than everything that is live. */
export function newestIsNotLive(
  prompt: Prompt,
  live: Live | undefined,
): boolean {
  return (
    live !== undefined &&
    live.variants.every((v) => v.version < prompt.latestVersion)
  );
}

/** True when `version` alone is live, so publishing it would change nothing. */
export function isOnlyLive(version: number, live: Live | undefined): boolean {
  return live?.variants.length === 1 && live.variants[0]?.version === version;
}

/** What a publication of `version` changes, given what is live in the environment. */
export function publishEffect(
  version: number,
  live: Live | undefined,
  environment: string,
): string {
  if (live === undefined)
    return `Nothing is published in ${environment} yet. Apps of ${environment} start to get v${version}.`;
  if (isOnlyLive(version, live))
    return `v${version} is already live in ${environment}.`;
  if (live.variants.length > 1)
    return `The split that is live in ${environment} ends (${variantsText(live.variants)}). Every conversation there gets v${version}.`;
  return `v${version} replaces ${variantsText(live.variants)} in ${environment}.`;
}
