/**
 * View models that the shared wire types do not cover. Everything else in the views uses the real
 * wire types of `shared/`.
 */

import type { IssueSlug } from "@/lib/issues";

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
}

/** Keys of the filters in use (issue included): the one source of the Filters button count and of the chips. */
export function activeFilterKeys(
  f: ConversationFilters,
): ("user" | "agent" | "dates" | "document" | "issue")[] {
  return [
    f.principalRef !== "" ? ("user" as const) : null,
    f.agentId !== null ? ("agent" as const) : null,
    f.dateMode !== "started" ? ("dates" as const) : null,
    f.document !== "" ? ("document" as const) : null,
    f.issue !== null ? ("issue" as const) : null,
  ].filter((k) => k !== null);
}
