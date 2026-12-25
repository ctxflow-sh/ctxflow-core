/**
 * View models that the shared wire types do not cover. Everything else in the views uses the real
 * wire types of `shared/`.
 */

import type { IssueSlug } from "@/lib/issues";
import type { ScoreFilterValue } from "@/lib/scores";

/** Filters of the conversations list (the query of `GET .../conversations`, as the inputs hold them). */
export interface ConversationFilters {
  principalRef: string;
  /** `AgentRef.id` of the agent; null for all. */
  agentId: string | null;
  /** Whether the range of the page bounds the first time the conversation was seen or any activity in it. */
  dateMode: "started" | "active";
  /** The Issues chip on (`?issue=`); null for all conversations. */
  issue: IssueSlug | null;
  /** Document (by declared `source_id`) the conversations retrieved, from Documents (`?document=`); empty for any. */
  document: string;
  /** Conversations with a turn that holds such a score; null for all. */
  score: ScoreFilterValue | null;
  /** Name of a prompt a model call of the conversation used (`?prompt=`); empty for any. */
  prompt: string;
  /** With `prompt`: the version used (`?promptVersion=`); null for any. */
  promptVersion: number | null;
}

/** Keys of the filters in use (issue included): the one source of the Filters button count and of the chips. */
export function activeFilterKeys(
  f: ConversationFilters,
): (
  | "user"
  | "agent"
  | "dates"
  | "document"
  | "prompt"
  | "promptVersion"
  | "issue"
  | "score"
)[] {
  return [
    f.principalRef !== "" ? ("user" as const) : null,
    f.agentId !== null ? ("agent" as const) : null,
    f.dateMode !== "started" ? ("dates" as const) : null,
    f.document !== "" ? ("document" as const) : null,
    f.prompt !== "" ? ("prompt" as const) : null,
    f.promptVersion !== null ? ("promptVersion" as const) : null,
    f.issue !== null ? ("issue" as const) : null,
    f.score !== null ? ("score" as const) : null,
  ].filter((k) => k !== null);
}
