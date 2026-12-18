import { z } from "zod";
import { isoDateTime, pageOutput } from "./contract/conventions";
import { itemLineageSchema, versionFactsSchema } from "./lineage";
import { metricsQuerySchema } from "./metrics";
import {
  omissionCountsSchema,
  omissionKindSchema,
  omissionSchema,
  unavailableOmissionKindSchema,
} from "./omission-kinds";
import {
  callActivitySchema,
  modelTransportSchema,
  protocolCallsSchema,
} from "./call-operations";
import {
  declaredOperationSchema,
  operationAccessSchema,
} from "./operation-access";
import { spanLinkSchema } from "./trace-read";

export type { OmissionCounts } from "./omission-kinds";

/** The stored name of a tool call that names no tool; every user-facing text says "Unnamed tool". */
export const UNNAMED_TOOL = "unknown";

/** Context items returned per tool call; more set `contextItemsTruncated`. */
export const MAX_ITEMS_PER_CALL = 200;

/** Largest page the read API returns. */
const MAX_PAGE_SIZE = 100;

/** Query of the list endpoints: keyset pagination by (time, id), newest cursor from `nextCursor`. */
export const pageQuerySchema = z.object({
  limit: z.number().int().min(1).max(MAX_PAGE_SIZE).default(50),
  cursor: z.string().min(1).max(200).optional(),
});

/**
 * Filters of the conversation list and of its issue counts: `agent` (id), `user` (the user id as
 * received, `principalRef`), `document` (the declared `source_id` of a document the conversation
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
  pageQuerySchema.extend({ kind: omissionKindSchema.optional() }),
);
export type ConversationsQuery = z.infer<typeof conversationsQuerySchema>;

/**
 * Response of `GET .../conversations/issue-counts`: of the `conversations` the filters match,
 * how many have at least one omission of each kind. A count is null for a kind that is not
 * available (it is then in `unavailable`). `stale_context` counts the conversations with a stale
 * item in a turn of the window.
 */
export const issueCountsSchema = z.object({
  conversations: z.number(),
  byKind: omissionCountsSchema,
  /** The kinds that are null in `byKind`, each with its reason and what unlocks it. */
  unavailable: z.array(unavailableOmissionKindSchema),
  /** Kinds whose count covers only part of the range, each with the reason (an undercount, shown as "n+"). */
  partial: z.array(z.object({ kind: omissionKindSchema, reason: z.string() })),
});
export type IssueCounts = z.infer<typeof issueCountsSchema>;

/**
 * A ref in a path: the id of a conversation or a turn, computed from the spans with no table
 * behind it (`TurnRefOf` and `ConversationRefOf` in `go/internal/trace/rules.go`). A turn ref is `<trace id>-<turn span id>`; a conversation
 * ref is a hash of its environment and key (22 characters), so a URL never shows the key. A numeric
 * row id is not a ref: it matches nothing here (404).
 */
const ref = z.string().min(1).max(128);

/** Params of `GET /api/environments/:environmentId/conversations`. */
const environmentParamsSchema = z.object({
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
 * Documents are declared `source_id`s of the chunks it retrieved, ordered by the turns that retrieved
 * them (most first), then by first retrieval, then by `source_id`. Tools are the tools it called
 * (a logical call with a tool row counts once, even when the tool retrieves; a bare retrieval
 * with no tool is left out), most calls first, then by name. Each list holds at
 * most `TOPICS_SHOWN` names; the count is of all.
 */
const conversationTopicsSchema = z.object({
  documents: z.array(z.string()),
  documentCount: z.number(),
  tools: z.array(z.string()),
  toolCount: z.number(),
});
export type ConversationTopics = z.infer<typeof conversationTopicsSchema>;

/** Names kept per list of `ConversationTopics`. */
export const TOPICS_SHOWN = 2;

const conversationSummarySchema = z.object({
  /** The conversation ref (the same as `ref`): a key for lists. */
  id: z.string(),
  /** Stable id for URLs and the read API paths: a hash of the environment and the conversation key. */
  ref: z.string(),
  /** The conversation id as emitted by the instrumentation. */
  key: z.string(),
  agent: agentRefSchema.nullable(),
  /** The user id as received (`user.id`). */
  principalRef: z.string().nullable(),
  /** ISO 8601 times. */
  firstSeen: isoDateTime,
  lastSeen: isoDateTime,
  turnCount: z.number(),
  /** Raw facts for the conversation name. */
  topics: conversationTopicsSchema,
  /**
   * Title the instrumentation declared for the conversation (`conversation.title`); null when
   * none. Never a computed name.
   */
  title: z.string().nullable(),
  /**
   * Omissions of the conversation by kind. Null for a kind the environment cannot compute,
   * never 0.
   */
  omissionsByKind: omissionCountsSchema,
  /** The kinds that are null in `omissionsByKind`, each with its reason (the same as `TurnDetail.unavailableOmissions`). */
  omissionKindsUnavailable: z.array(unavailableOmissionKindSchema),
});
export type ConversationSummary = z.infer<typeof conversationSummarySchema>;

/**
 * One page of conversations. `omissionKindsUnavailable` is the same on every page (and on an empty
 * one): the kinds the environment cannot compute, so a view can say "not measured" for a `kind`
 * filter that lists nothing instead of "no conversation".
 */
export const conversationPageSchema = pageOutput(
  conversationSummarySchema,
).extend({
  omissionKindsUnavailable: z.array(unavailableOmissionKindSchema),
});
export type ConversationPage = z.infer<typeof conversationPageSchema>;

export const turnSummarySchema = z.object({
  /** The turn ref (the same as `ref`): a key for lists. */
  id: z.string(),
  /** Stable id for URLs and the read API paths: `<trace_id>-<turn_span_id>`. */
  ref: z.string(),
  /** Ref of the conversation the turn belongs to; null when it names none. */
  conversationRef: z.string().nullable(),
  /** 1-based order inside the conversation; null for a turn with no conversation. */
  seq: z.number().nullable(),
  traceId: z.string(),
  startedAt: isoDateTime.nullable(),
  endedAt: isoDateTime.nullable(),
  tokensIn: z.number().nullable(),
  tokensOut: z.number().nullable(),
  model: z.string().nullable(),
  /** `error` when the span failed; `ok` when it finished without an error (an unset OpenTelemetry status counts as `ok`); `unset` only while it has no end time. */
  status: z.string().nullable(),
  /**
   * Omissions of the turn by kind, for the state dot of a timeline row. Null for a kind the environment
   * cannot compute, never 0.
   */
  omissionsByKind: omissionCountsSchema,
});
export type TurnSummary = z.infer<typeof turnSummarySchema>;

/** Keys of `ContextItemView.declaredSource` the UI shows (the source semconv keys, namespaced as sent). */
export const DECLARED_SOURCE_ID = "ctxflow.source_id";
export const DECLARED_SOURCE_VERSION = "ctxflow.source_version";
export const DECLARED_SOURCE_HASH = "ctxflow.source_hash";
/** Key of a record item: the data source the tool read from (the group of Records). */
export const DECLARED_DATA_SOURCE = "ctxflow.data.source";

const contextItemViewSchema = z.object({
  rank: z.number(),
  /** `chunk`, or `record` (a row read by a tool: `declaredSource` then has `ctxflow.data.source` and, when the app declared it, `ctxflow.data.kind` (optional), and the item `ref` and `ctxflow.source_id` are `<source>/<id>`). */
  kind: z.string(),
  ref: z.string(),
  score: z.number().nullable(),
  declaredSource: z.record(z.string(), z.string()).nullable(),
  /** True when the edge sent a content hash (the hash itself is not exposed). */
  hasContentHash: z.boolean(),
  /**
   * 1-based position of the item among the distinct `item_ref`s of its document (the declared
   * `source_id`, or the items without one) in the environment, by first retrieval then `item_ref`:
   * order of appearance, not position in the original. Null for an item with no id of its own and
   * for a record (it is no chunk).
   */
  chunkOrdinal: z.number().nullable(),
  /** Facts of the version the item declared (or of its source hash); null when it names none. */
  version: versionFactsSchema.nullable(),
  /** Title the instrumentation declared for the item's document or record; null when none. */
  sourceTitle: z.string().nullable(),
  /**
   * State of the chunk in the index and of its source when it was retrieved. Read at
   * request time: a late observer event changes it on the next call. Never a default value: an
   * unknown state says why and what unlocks it.
   */
  lineage: itemLineageSchema,
});
export type ContextItemView = z.infer<typeof contextItemViewSchema>;

const toolCallViewSchema = z.object({
  /** The span id of the call: unique inside the turn. */
  id: z.string(),
  /** Span id of the call: with the turn ref and the item rank it names an item. */
  spanRef: z.string(),
  /** The received span of the call, for the trace explorer. */
  span: spanLinkSchema,
  toolName: z.string(),
  side: z.string(),
  kind: z.string().nullable(),
  /**
   * The row is a tool call by the one definition of the server (`isToolCall`): kind `tool` (or
   * none), or a retrieval with a name of its own. The generic retrieval span and a rerank are not.
   */
  tool: z.boolean(),
  /** `error` when the span failed; `ok` when it finished without an error (an unset OpenTelemetry status counts as `ok`); `unset` only while it has no end time. */
  status: z.string().nullable(),
  /** Links the client and server side of the same call. */
  pairId: z.string().nullable(),
  /** Rows with the same key are one call (the server's call-pairing rule); the client groups the rows of a call by it. */
  callKey: z.string(),
  /** The call crosses a process boundary (span kind CLIENT, MCP or RPC), as the span says; Tools adds a server span. */
  remote: z.boolean(),
  /** ISO 8601 start and end of the call's span; null when the span did not report it (or predates it). */
  startedAt: isoDateTime.nullable(),
  endedAt: isoDateTime.nullable(),
  contextItems: z.array(contextItemViewSchema),
  /** True when the call returned more than `MAX_ITEMS_PER_CALL` items (the first are shown). */
  contextItemsTruncated: z.boolean(),
  /** MCP server of the call; null for a tool that is no MCP call. */
  serverName: z.string().nullable(),
  /** What the tool did, observed in its child calls and `data.write`; null before the replay of an old chain. */
  access: operationAccessSchema.nullable(),
  /** What the tool said it does (`ctxflow.data.operation`), as declared; checked, not obeyed. */
  declaredOperation: declaredOperationSchema.nullable(),
  /** The tool declared one thing and its calls did another: the UI says "declared read · observed write". */
  declaredMismatch: z.boolean(),
  /** Its HTTP, database and MCP calls (protocol calls and model transport are apart), and the records it wrote. */
  activity: callActivitySchema,
});
export type ToolCallView = z.infer<typeof toolCallViewSchema>;

/**
 * Where a turn sits in its conversation, computed by the server for the open turn (turns are
 * ordered by start time, then id). The totals and prev/next of a view come from here, never from
 * a list of turns assembled by the client.
 */
const conversationContextSchema = z.object({
  turnCount: z.number(),
  /** 1-based position of the turn among the turns of the conversation. */
  position: z.number(),
  prevTurnRef: z.string().nullable(),
  nextTurnRef: z.string().nullable(),
  /** First start and last end among the turns of the conversation (ISO 8601). */
  startedAt: isoDateTime.nullable(),
  endedAt: isoDateTime.nullable(),
  /** ISO 8601 first time the conversation was seen (`ConversationSummary.firstSeen`). */
  firstSeen: isoDateTime,
  /** Raw facts for the conversation name, the same as `ConversationSummary.topics`. */
  topics: conversationTopicsSchema,
  /** Title the instrumentation declared; null when none. */
  title: z.string().nullable(),
  /** Omissions of the whole conversation by kind (null: not measurable here, never 0). */
  omissionsByKind: omissionCountsSchema,
});
export type ConversationContext = z.infer<typeof conversationContextSchema>;

/** Query of `GET .../turns/:turnRef/neighbours`: how many turns to return on each side. */
export const neighboursQuerySchema = z.object({
  radius: z.number().int().min(1).max(20).default(10),
});

/** The step a turn runs in: a turn of an agent that ran inside a pipeline step has no conversation. */
const turnStepContextSchema = z.object({
  /** Ref of the run page; null when the run has none (a step with no pipeline in a trace that has some). */
  runRef: z.string().nullable(),
  /** Declared name of the run, null when none. */
  runName: z.string().nullable(),
  stepName: z.string(),
  stepStatus: z.enum(["ok", "failed"]),
  attempt: z.number().nullable(),
});
export type TurnStepContext = z.infer<typeof turnStepContextSchema>;

export const turnDetailSchema = turnSummarySchema.extend({
  /** The received root span of the turn, for the trace explorer. */
  span: spanLinkSchema,
  /** The step the turn runs in; null for a turn outside any step. */
  step: turnStepContextSchema.nullable(),
  /** The conversation the turn belongs to; null when it names none. */
  conversation: conversationContextSchema.nullable(),
  /** The conversation id as emitted by the instrumentation; null when the turn names none. */
  conversationKey: z.string().nullable(),
  agent: agentRefSchema.nullable(),
  principalRef: z.string().nullable(),
  closed: z.boolean(),
  toolCalls: z.array(toolCallViewSchema),
  /** Calls and record writes that ran in no tool ("Outside a tool"). */
  outsideTool: callActivitySchema,
  /** MCP protocol calls of the turn. */
  protocolCalls: protocolCallsSchema,
  /** HTTP transport of the model calls, folded under each. */
  modelTransport: z.array(modelTransportSchema),
  /** Omissions of the turn, only of the kinds the environment can compute (see `Omission`). */
  omissions: z.array(omissionSchema),
  /** Omission kinds left out because the environment lacks their signals, each with the reason (never a 0). */
  unavailableOmissions: z.array(unavailableOmissionKindSchema),
});
export type TurnDetail = z.infer<typeof turnDetailSchema>;
