import { z } from "zod";
import { metricsQuerySchema } from "./metrics";
import type { Omission } from "./omissions";

/** Context items returned per tool call; more set `contextItemsTruncated`. */
export const MAX_ITEMS_PER_CALL = 200;

/** Largest page the read API returns. */
const MAX_PAGE_SIZE = 100;

/** Query of the list endpoints: keyset pagination by (time, id), newest cursor from `nextCursor`. */
export const pageQuerySchema = z.object({
  limit: z.coerce.number().int().min(1).max(MAX_PAGE_SIZE).default(50),
  cursor: z.string().min(1).max(200).optional(),
});

/**
 * Query of `GET /api/environments/:environmentId/conversations`. Filters: `agent` (id), `user` (the
 * user id as received, `principalRef`) and `from` (inclusive) / `to` (exclusive). With `dateMode`
 * `started` (default) they bound the first time the conversation was seen; with `active` the
 * conversation matches when `last_seen >= from` and `first_seen < to` (any activity in the range). Same names and format as the metrics and omissions queries.
 */
export const conversationsQuerySchema = metricsQuerySchema.and(
  pageQuerySchema.extend({
    user: z.string().min(1).max(256).optional(),
    /** `started` (default): first_seen in [from, to). `active`: the conversation overlaps it. */
    dateMode: z.enum(["started", "active"]).default("started"),
  }),
);
export type ConversationsQuery = z.infer<typeof conversationsQuerySchema>;

const id = z.coerce.number().int().positive();

/** Params of `GET /api/environments/:environmentId/conversations`. */
export const environmentParamsSchema = z.object({
  environmentId: z.string().min(1),
});

/** Params of `GET .../conversations/:conversationId/turns`. */
export const conversationParamsSchema = environmentParamsSchema.extend({
  conversationId: id,
});

/** Params of `GET .../turns/:turnId`. */
export const turnParamsSchema = environmentParamsSchema.extend({
  turnId: id,
});

/** One page of a list; `nextCursor` is null on the last page. */
export interface Page<T> {
  items: T[];
  nextCursor: string | null;
}

interface AgentRef {
  id: number;
  serviceName: string;
  name: string | null;
}

export interface ConversationSummary {
  id: number;
  /** The conversation id as emitted by the instrumentation. */
  key: string;
  agent: AgentRef | null;
  /** The user id as received (`user.id`). */
  principalRef: string | null;
  /** ISO 8601 times. */
  firstSeen: string;
  lastSeen: string;
  turnCount: number;
}

export interface TurnSummary {
  id: number;
  conversationId: number | null;
  /** Order inside the conversation. */
  seq: number | null;
  traceId: string;
  startedAt: string | null;
  endedAt: string | null;
  tokensIn: number | null;
  tokensOut: number | null;
  model: string | null;
  status: string | null;
}

export interface ContextItemView {
  rank: number;
  kind: string;
  ref: string;
  score: number | null;
  declaredC1: Record<string, string> | null;
  /** True when the edge sent a content hash (the hash itself is not exposed). */
  hasContentHash: boolean;
}

export interface ToolCallView {
  id: number;
  toolName: string;
  side: string;
  kind: string | null;
  status: string | null;
  /** Links the client and server side of the same call. */
  pairId: string | null;
  contextItems: ContextItemView[];
  /** True when the call returned more than `MAX_ITEMS_PER_CALL` items (the first are shown). */
  contextItemsTruncated: boolean;
}

export interface TurnDetail extends TurnSummary {
  agent: AgentRef | null;
  principalRef: string | null;
  closed: boolean;
  toolCalls: ToolCallView[];
  /** Omissions of the turn, only of the kinds the environment can compute (see `Omission`). */
  omissions: Omission[];
}
