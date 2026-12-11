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
  /** `YYYY-MM-DD`, inclusive; empty for no bound. */
  from: string;
  /** `YYYY-MM-DD`, inclusive; empty for no bound. */
  to: string;
  /** Whether the dates bound the first time the conversation was seen or any activity in it. */
  dateMode: "started" | "active";
  /** The Issues chip on (`?issue=`); null for all conversations. */
  issue: IssueSlug | null;
  /** Document (C1 `source_id`) the conversations retrieved, from Documents (`?document=`); empty for any. */
  document: string;
}
