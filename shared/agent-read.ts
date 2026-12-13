import { z } from "zod";
import { metricsQuerySchema } from "./metrics";
import type { ItemLineage, VersionFacts } from "./lineage";
import type { Omission, UnavailableOmissionKind } from "./omissions";
import { OMISSION_KINDS, type OmissionKind } from "./omission-kinds";
import type {
  CallActivity,
  ModelTransport,
  ProtocolCalls,
} from "./call-operations";
import type { DeclaredOperation, OperationAccess } from "./operation-access";
import type { SpanLink } from "./trace-read";

/** The stored name of a tool call that names no tool; every user-facing text says "Unnamed tool". */
export const UNNAMED_TOOL = "unknown";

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
 * how many have at least one omission of each kind. A count is null for a kind that is not
 * available (it is then in `unavailable`) and for `stale_context`, which has no per-conversation
 * count: its list (`?issue=stale`) is the exact answer.
 */
export interface IssueCounts {
  conversations: number;
  byKind: OmissionCounts;
  /** The kinds that are null in `byKind`, each with its reason and what unlocks it. */
  unavailable: UnavailableOmissionKind[];
}

/**
 * A ref in a path: the id of a conversation or a turn, computed from the spans with no table
 * behind it (`server/analytics/refs.ts`). A turn ref is `<trace id>-<turn span id>`; a conversation
 * ref is a hash of its environment and key (22 characters), so a URL never shows the key. A numeric
 * row id is not a ref: it matches nothing here (404).
 */
const ref = z.string().min(1).max(128);

/** Params of `GET /api/environments/:environmentId/conversations`. */
export const environmentParamsSchema = z.object({
  environmentId: z.string().min(1),
});

/** Params of `GET .../conversations/:conversationRef/turns`. */
export const conversationParamsSchema = environmentParamsSchema.extend({
  conversationRef: ref,
});

/** Params of `GET .../turns/:turnRef`. */
export const turnParamsSchema = environmentParamsSchema.extend({
  turnRef: ref,
});

/** One page of a list; `nextCursor` is null on the last page. */
export interface Page<T> {
  items: T[];
  nextCursor: string | null;
}

/**
 * An agent as the read API names it. It has no row of its own: `id` is the agent name of
 * its turn spans, else their agent key (the value of the `agent` filter), `serviceName` the
 * service of one of them.
 */
export const agentRefSchema = z.object({
  id: z.string(),
  serviceName: z.string(),
  name: z.string().nullable(),
});
export type AgentRef = z.infer<typeof agentRefSchema>;

/**
 * What a conversation was about, as raw facts for its name (`displayName`, kind `conversation`).
 * Documents are C1 `source_id`s of the chunks it retrieved, ordered by the turns that retrieved
 * them (most first), then by first retrieval, then by `source_id`. Tools are the non-retrieval
 * tools it called (a call with a retrieval row, named or not, is left out), most calls first,
 * then by name (a logical call counts once). Each list holds at
 * most `TOPICS_SHOWN` names; the count is of all.
 */
export interface ConversationTopics {
  documents: string[];
  documentCount: number;
  tools: string[];
  toolCount: number;
}

/** Names kept per list of `ConversationTopics`. */
export const TOPICS_SHOWN = 2;

export interface ConversationSummary {
  /** The conversation ref (the same as `ref`): a key for lists. */
  id: string;
  /** Stable id for URLs and the read API paths: a hash of the environment and the conversation key. */
  ref: string;
  /** The conversation id as emitted by the instrumentation. */
  key: string;
  agent: AgentRef | null;
  /** The user id as received (`user.id`). */
  principalRef: string | null;
  /** ISO 8601 times. */
  firstSeen: string;
  lastSeen: string;
  turnCount: number;
  /** Raw facts for the conversation name. */
  topics: ConversationTopics;
  /**
   * Title the instrumentation declared for the conversation (`conversation.title`); null when
   * none. Never a computed name.
   */
  title: string | null;
  /**
   * Omissions of the conversation by kind. Null for a kind the environment cannot compute,
   * never 0.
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
  /** The turn ref (the same as `ref`): a key for lists. */
  id: string;
  /** Stable id for URLs and the read API paths: `<trace_id>-<turn_span_id>`. */
  ref: string;
  /** Ref of the conversation the turn belongs to; null when it names none. */
  conversationRef: string | null;
  /** 1-based order inside the conversation; null for a turn with no conversation. */
  seq: number | null;
  traceId: string;
  startedAt: string | null;
  endedAt: string | null;
  tokensIn: number | null;
  tokensOut: number | null;
  model: string | null;
  status: string | null;
  /**
   * Omissions of the turn by kind, for the state dot of a timeline row. Null for a kind the environment
   * cannot compute, never 0.
   */
  omissionsByKind: OmissionCounts;
}

/** Keys of `ContextItemView.declaredC1` the UI shows (the C1 semconv keys, namespaced as sent). */
export const DECLARED_SOURCE_ID = "ctxflow.source_id";
export const DECLARED_SOURCE_VERSION = "ctxflow.source_version";
export const DECLARED_SOURCE_HASH = "ctxflow.source_hash";
/** C7 key of a record item: the data source the tool read from (the group of Records). */
export const DECLARED_DATA_SOURCE = "ctxflow.data.source";

export interface ContextItemView {
  rank: number;
  /** `chunk`, or `record` (a row read by a tool: `declaredC1` then has `ctxflow.data.source` and, when the app declared it, `ctxflow.data.kind` (optional), and the item `ref` and `ctxflow.source_id` are `<source>/<id>`). */
  kind: string;
  ref: string;
  score: number | null;
  declaredC1: Record<string, string> | null;
  /** True when the edge sent a content hash (the hash itself is not exposed). */
  hasContentHash: boolean;
  /**
   * 1-based position of the item among the distinct `item_ref`s of its document (the C1
   * `source_id`, or the items without one) in the environment, by first retrieval then `item_ref`:
   * order of appearance, not position in the original. Null for an item with no id of its own and
   * for a record (it is no chunk).
   */
  chunkOrdinal: number | null;
  /** Facts of the version the item declared (or of its source hash); null when it names none. */
  version: VersionFacts | null;
  /** Title the instrumentation declared for the item's document or record; null when none. */
  sourceTitle: string | null;
  /**
   * State of the chunk in the index (C4) and of its source (C6) when it was retrieved. Read at
   * request time: a late observer event changes it on the next call. Never a default value: an
   * unknown state says why and what unlocks it.
   */
  lineage: ItemLineage;
}

export interface ToolCallView {
  /** The span id of the call: unique inside the turn. */
  id: string;
  /** Span id of the call: with the turn ref and the item rank it names an item. */
  spanRef: string;
  /** The received span of the call, for the trace explorer. */
  span: SpanLink;
  toolName: string;
  side: string;
  kind: string | null;
  /**
   * The row is a tool call by the one definition of the server (`isToolCall`): kind `tool` (or
   * none), or a retrieval with a name of its own. The generic retrieval span and a rerank are not.
   */
  tool: boolean;
  status: string | null;
  /** Links the client and server side of the same call. */
  pairId: string | null;
  /** Rows with the same key are one call (`call-pairing.ts`); the client groups the rows of a call by it. */
  callKey: string;
  /** The call crosses a process boundary (span kind CLIENT, MCP or RPC), as the span says; Tools adds a server span. */
  remote: boolean;
  /** ISO 8601 start and end of the call's span; null when the span did not report it (or predates it). */
  startedAt: string | null;
  endedAt: string | null;
  contextItems: ContextItemView[];
  /** True when the call returned more than `MAX_ITEMS_PER_CALL` items (the first are shown). */
  contextItemsTruncated: boolean;
  /** MCP server of the call; null for a tool that is no MCP call. */
  serverName: string | null;
  /** What the tool did, observed in its child calls and `data.write`; null before the replay of an old chain. */
  access: OperationAccess | null;
  /** What the tool said it does (`ctxflow.data.operation`), as declared; checked, not obeyed. */
  declaredOperation: DeclaredOperation | null;
  /** The tool declared one thing and its calls did another: the UI says "declared read · observed write". */
  declaredMismatch: boolean;
  /** Its HTTP, database and MCP calls (protocol calls and model transport are apart), and the records it wrote. */
  activity: CallActivity;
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
  prevTurnRef: string | null;
  nextTurnRef: string | null;
  /** First start and last end among the turns of the conversation (ISO 8601). */
  startedAt: string | null;
  endedAt: string | null;
  /** ISO 8601 first time the conversation was seen (`ConversationSummary.firstSeen`). */
  firstSeen: string;
  /** Raw facts for the conversation name, the same as `ConversationSummary.topics`. */
  topics: ConversationTopics;
  /** Title the instrumentation declared; null when none. */
  title: string | null;
  /** Omissions of the whole conversation by kind (null: not measurable here, never 0). */
  omissionsByKind: OmissionCounts;
}

/** Query of `GET .../turns/:turnRef/neighbours`: how many turns to return on each side. */
export const neighboursQuerySchema = z.object({
  radius: z.coerce.number().int().min(1).max(20).default(10),
});

/** The step a turn runs in: a turn of an agent that ran inside a pipeline step has no conversation. */
export interface TurnStepContext {
  /** Ref of the run page; null when the run has none (a step with no pipeline in a trace that has some). */
  runRef: string | null;
  /** Declared name of the run, null when none. */
  runName: string | null;
  stepName: string;
  stepStatus: "ok" | "failed";
  attempt: number | null;
}

export interface TurnDetail extends TurnSummary {
  /** The received root span of the turn, for the trace explorer. */
  span: SpanLink;
  /** The step the turn runs in; null for a turn outside any step. */
  step: TurnStepContext | null;
  /** The conversation the turn belongs to; null when it names none. */
  conversation: ConversationContext | null;
  /** The conversation id as emitted by the instrumentation; null when the turn names none. */
  conversationKey: string | null;
  agent: AgentRef | null;
  principalRef: string | null;
  closed: boolean;
  toolCalls: ToolCallView[];
  /** Calls and record writes that ran in no tool ("Outside a tool"). */
  outsideTool: CallActivity;
  /** MCP protocol calls of the turn. */
  protocolCalls: ProtocolCalls;
  /** HTTP transport of the model calls, folded under each. */
  modelTransport: ModelTransport[];
  /** Omissions of the turn, only of the kinds the environment can compute (see `Omission`). */
  omissions: Omission[];
  /** Omission kinds left out because the environment lacks their signals, each with the reason (never a 0). */
  unavailableOmissions: UnavailableOmissionKind[];
}
