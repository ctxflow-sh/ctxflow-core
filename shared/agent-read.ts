import { z } from "zod";
import { metricsQuerySchema } from "./metrics";
import type { ItemLineage } from "./lineage";
import type { Omission, UnavailableOmissionKind } from "./omissions";
import { OMISSION_KINDS, type OmissionKind } from "./omission-kinds";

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
 * Filters of the conversation list and of its issue counts: `agent` (id), `user` (the user id as
 * received, `principalRef`), `document` (the C1 `source_id` of a document the conversation
 * retrieved) and `from` (inclusive) / `to` (exclusive). With `dateMode` `started` (default) the
 * range bounds the first time the conversation was seen; with `active` the conversation matches
 * when `last_seen >= from` and `first_seen < to` (any activity in the range). Same names and
 * format as the metrics and omissions queries.
 */
export const conversationFiltersSchema = metricsQuerySchema.and(
  z.object({
    user: z.string().min(1).max(256).optional(),
    /** `started` (default): first_seen in [from, to). `active`: the conversation overlaps it. */
    dateMode: z.enum(["started", "active"]).default("started"),
    /** The `source_id` of a document (the catalog's document key): conversations that retrieved a chunk of it. */
    document: z.string().min(1).max(4096).optional(),
  }),
);
export type ConversationListFilters = z.infer<typeof conversationFiltersSchema>;

/**
 * Query of `GET /api/environments/:environmentId/conversations`: the filters, a page and `kind`
 * (one omission kind: only conversations with at least one omission of it).
 */
export const conversationsQuerySchema = conversationFiltersSchema.and(
  pageQuerySchema.extend({ kind: z.enum(OMISSION_KINDS).optional() }),
);
export type ConversationsQuery = z.infer<typeof conversationsQuerySchema>;

/**
 * Omissions of one kind per conversation. Null for a kind the environment cannot compute (its
 * signals are missing): never 0, the reader says "n/a".
 */
export type OmissionCounts = Record<OmissionKind, number | null>;

/**
 * Response of `GET .../conversations/issue-counts`: of the `conversations` the filters match,
 * how many have at least one omission of each kind (null for a kind that is not available).
 */
export interface IssueCounts {
  conversations: number;
  byKind: OmissionCounts;
  /** The kinds that are null in `byKind`, each with its reason and what unlocks it. */
  unavailable: UnavailableOmissionKind[];
}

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
   * Omissions of the conversation by kind (`context_ignored` is "no overlap detected", a hint,
   * not an issue: a reader does not add it to the others). Null for a kind the environment
   * cannot compute, never 0.
   */
  omissionsByKind: OmissionCounts;
  /** The kinds that are null in `omissionsByKind`, each with its reason (the same as `TurnDetail.unavailableOmissions`). */
  omissionKindsUnavailable: UnavailableOmissionKind[];
}

/**
 * One page of conversations. `omissionKindsUnavailable` is the same on every page (and on an empty
 * one): the kinds the environment cannot compute, so a view can say "not measured" for a `kind`
 * filter that lists nothing instead of "no conversation".
 */
export interface ConversationPage extends Page<ConversationSummary> {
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
  /**
   * Omissions of the turn by kind, for the state dot of a turn tab. Null for a kind the environment
   * cannot compute, never 0 (`context_ignored` is "no overlap detected": a hint, not an issue).
   */
  omissionsByKind: OmissionCounts;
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
  /** ISO 8601 start and end of the call's span; null when the span did not report it (or predates it). */
  startedAt: string | null;
  endedAt: string | null;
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

/**
 * Where a turn sits in its conversation, computed by the server for the open turn (turns are
 * ordered by start time, then id). The totals and prev/next of a view come from here, never from
 * a list of turns assembled by the client.
 */
export interface ConversationContext {
  turnCount: number;
  /** 1-based position of the turn among the turns of the conversation. */
  position: number;
  prevTurnId: number | null;
  nextTurnId: number | null;
  /** First start and last end among the turns of the conversation (ISO 8601). */
  startedAt: string | null;
  endedAt: string | null;
  /** Omissions of the whole conversation by kind (null: not measurable here, never 0). */
  omissionsByKind: OmissionCounts;
}

/** Query of `GET .../turns/:turnId/neighbours`: how many turns to return on each side. */
export const neighboursQuerySchema = z.object({
  radius: z.coerce.number().int().min(1).max(20).default(10),
});

export interface TurnDetail extends TurnSummary {
  /** The conversation the turn belongs to; null when it names none. */
  conversation: ConversationContext | null;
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
