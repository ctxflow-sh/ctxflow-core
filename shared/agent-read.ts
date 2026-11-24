import { z } from "zod";
import { metricsQuerySchema } from "./metrics";
import type { ItemLineage } from "./lineage";
import type { Omission, UnavailableOmissionKind } from "./omissions";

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

/** An agent as the read API names it. */
export interface AgentRef {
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
  /**
   * Tool calls of the conversation, counted as the actions view counts them: logical calls of
   * kind `tool` (a client + server pair counts once; retrieval and rerank calls are not tool
   * calls). Null without S3.
   */
  toolCalls: number | null;
  /** Of `toolCalls`, those with status error on either side (the actions `failures`); null without S3. */
  failedToolCalls: number | null;
  /**
   * Omissions of the kinds the environment can compute (see `omissionKindsUnavailable`). A count
   * with unavailable kinds is PARTIAL: the reader must say so, never present it as a total. Null
   * only when no kind is available.
   */
  omissions: number | null;
  /** Omission kinds not counted in `omissions`, each with its reason (the same as `TurnDetail.unavailableOmissions`). */
  omissionKindsUnavailable: UnavailableOmissionKind[];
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

/** Keys of `ContextItemView.declaredC1` the UI shows (the C1 semconv keys, namespaced as sent). */
export const DECLARED_SOURCE_ID = "ctxflow.source_id";
export const DECLARED_SOURCE_VERSION = "ctxflow.source_version";
export const DECLARED_SOURCE_HASH = "ctxflow.source_hash";

export interface ContextItemView {
  rank: number;
  kind: string;
  ref: string;
  score: number | null;
  declaredC1: Record<string, string> | null;
  /** True when the edge sent a content hash (the hash itself is not exposed). */
  hasContentHash: boolean;
  /**
   * State of the chunk in the index (C4) and of its source (C6) when it was retrieved. Read at
   * request time: a late observer event changes it on the next call. Never a default value: an
   * unknown state says why and what unlocks it.
   */
  lineage: ItemLineage;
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

/** Usage method whose verdicts the API reports (the one metric M8 and the omissions use). */
export const USAGE_METHOD = "lexical-overlap-v1";

/** Verdict of the usage evaluator on one retrieved item of a turn. */
export interface ItemUsage {
  /** The item ref the verdict is about (the `ref` of a `ContextItemView`). */
  ref: string;
  /** True when the item text overlaps the answer (overlap detected). */
  used: boolean;
  /** Overlap measure, 0..1. */
  overlap: number;
}

/** Usage assessment of a turn: only the items that were scored have a verdict. */
export interface TurnUsage {
  method: typeof USAGE_METHOD;
  /** Overlap threshold the evaluator applied; null when it did not say. */
  threshold: number | null;
  /** Assessments of the turn (scored or not, linked or not). 0: the turn was not assessed. */
  assessments: number;
  /**
   * True when the turn has assessments and every one reports all the retrievals (the M8 rule).
   * When false with `assessments > 0` the verdicts are provisional: M8 and the omissions leave the turn out.
   */
  complete: boolean;
  /** Items scored and linked to a retrieved item, one per ref. */
  items: ItemUsage[];
}

export interface TurnDetail extends TurnSummary {
  /** The conversation id as emitted by the instrumentation; null when the turn names none. */
  conversationKey: string | null;
  agent: AgentRef | null;
  principalRef: string | null;
  closed: boolean;
  toolCalls: ToolCallView[];
  /** Omissions of the turn, only of the kinds the environment can compute (see `Omission`). */
  omissions: Omission[];
  /** Omission kinds left out because the environment lacks their signals, each with the reason (never a 0). */
  unavailableOmissions: UnavailableOmissionKind[];
  /** Usage verdicts of the retrieved items; null when the environment has no S7 (usage). */
  usage: TurnUsage | null;
}
