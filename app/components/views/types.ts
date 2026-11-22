/**
 * View models that the shared wire types do not cover. `UserAction` and `ActionsSummary` are
 * still PROPOSED contracts (the actions view is wired separately); when wired, move them to
 * `shared/`. Everything else in the views uses the real wire types of `shared/`.
 */

/** Filters of the conversations list (the query of `GET .../conversations`, as the inputs hold them). */
export interface ConversationFilters {
  principalRef: string;
  agentId: number | null;
  /** `YYYY-MM-DD`, inclusive; empty for no bound. */
  from: string;
  /** `YYYY-MM-DD`, inclusive; empty for no bound. */
  to: string;
  /** Whether the dates bound the first time the conversation was seen or any activity in it. */
  dateMode: "started" | "active";
}

/** One tool call of an end user (proposed row of `GET .../actions`). */
export interface UserAction {
  toolCallId: number;
  principalRef: string;
  toolName: string;
  status: "ok" | "error";
  /** Call crosses a process boundary (client + server twin). */
  remote: boolean;
  occurredAt: string;
  conversationId: number;
  conversationKey: string;
  turnId: number;
}

/** Aggregates on top of the actions list (proposed). */
export interface ActionsSummary {
  total: number;
  failed: number;
  users: number;
  byTool: { toolName: string; total: number; failed: number }[];
}
