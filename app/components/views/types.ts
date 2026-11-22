/**
 * View models that the shared wire types do not cover yet. Each one is a PROPOSED contract
 * for M08 T3 (query API): when the endpoint exists, move the type to `shared/` and import it
 * from there. Everything else in the views uses the real wire types of `shared/`.
 */
import type { ConversationSummary } from "#shared/agent-read";

/** Conversation row with the per-row key facts the list needs (proposed: extends `ConversationSummary`). */
export interface ConversationRow extends ConversationSummary {
  /** Tool calls in the conversation; null when S3 is absent. */
  toolCalls: number | null;
  /** Tool calls with status error; null when S3 is absent. */
  failedToolCalls: number | null;
  /** Omissions of every available kind; null when none can be computed. */
  omissions: number | null;
}

/** Filters of the conversations list (proposed query of `GET .../conversations`). */
export interface ConversationFilters {
  principalRef: string;
  agentId: number | null;
  from: string;
  to: string;
}

/** Usage method and verdict of one retrieved item (proposed: part of the turn detail). */
export interface ItemUsage {
  /** The item ref the verdict is about. */
  ref: string;
  /** True when the item text overlaps the answer (overlap detected). */
  used: boolean;
  /** Overlap measure, 0..1. */
  overlap: number;
}

/** Usage assessment of a turn (proposed: part of the turn detail). */
export interface TurnUsage {
  method: "lexical-overlap-v1";
  /** True when the assessment reports all the retrievals of the turn. */
  complete: boolean;
  items: ItemUsage[];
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
