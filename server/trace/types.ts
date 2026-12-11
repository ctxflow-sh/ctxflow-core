/**
 * Types of the normalizer (M06 T2): the ledger payloads an adapter reads, the entity drafts it
 * returns and the adapter contract. Adapters are pure: same input, same output, no I/O.
 */
import { z } from "zod";
import type { sourceEvent, StepDeclared } from "../db/schema";
import type {
  AccessBasis,
  DeclaredOperation,
  OperationAccess,
} from "../../shared/operation-access";

import type { JsonValue } from "../ledger";
import type { DeclaredC1 } from "../semconv";

// --- Ledger payloads, read back from jsonb with zod (no casts) ---

export interface PayloadAnyValue {
  stringValue?: string;
  boolValue?: boolean;
  /** Always a decimal string in the ledger. */
  intValue?: string;
  doubleValue?: number;
  arrayValue?: { values: PayloadAnyValue[] };
  kvlistValue?: { values: PayloadKeyValue[] };
  bytesValue?: string;
}
export interface PayloadKeyValue {
  key: string;
  value: PayloadAnyValue;
}

const anyValue: z.ZodType<PayloadAnyValue> = z.lazy(() =>
  z.object({
    stringValue: z.string().optional(),
    boolValue: z.boolean().optional(),
    intValue: z.string().optional(),
    doubleValue: z.number().optional(),
    arrayValue: z.object({ values: z.array(anyValue) }).optional(),
    kvlistValue: z.object({ values: z.array(keyValue) }).optional(),
    bytesValue: z.string().optional(),
  }),
);
const keyValue: z.ZodType<PayloadKeyValue> = z.lazy(() =>
  z.object({ key: z.string(), value: anyValue }),
);
const attributeList = z.array(keyValue);

const spanPayloadSchema = z.object({
  traceId: z.string(),
  spanId: z.string(),
  parentSpanId: z.string(),
  /** OTLP span flags; bit 0x200 says the parent is remote. */
  flags: z.number().default(0),
  name: z.string(),
  kind: z.number(),
  startTimeUnixNano: z.string(),
  endTimeUnixNano: z.string(),
  attributes: attributeList,
  /** Links as the ingest validated them (lowercase hex ids), without their content attributes. */
  links: z
    .array(
      z.object({
        traceId: z.string(),
        spanId: z.string(),
        traceState: z.string().default(""),
        attributes: attributeList.default([]),
      }),
    )
    .default([]),
  /** Not loaded by the normalizer (see `loadSpans`); the span append (`normalizeSpan`) reads them from the whole payload. */
  events: z
    .array(
      z.object({
        timeUnixNano: z.string(),
        name: z.string(),
        attributes: attributeList,
      }),
    )
    .default([]),
  status: z.object({ code: z.number() }),
});
export type SpanPayload = z.infer<typeof spanPayloadSchema>;

/** Payload of a `span` event of the ledger. */
export const spanEventSchema = z.object({
  resource_hash: z.string(),
  scope_hash: z.string(),
  span: spanPayloadSchema,
});

export const resourcePayloadSchema = z.object({
  attributes: attributeList,
  schemaUrl: z.string(),
});
export type ResourcePayload = z.infer<typeof resourcePayloadSchema>;

export const scopePayloadSchema = z.object({
  name: z.string(),
  version: z.string(),
  attributes: attributeList,
  schemaUrl: z.string(),
});
export type ScopePayload = z.infer<typeof scopePayloadSchema>;

/** Typed reader of an attribute list (first occurrence of a key wins). */
export class Attributes {
  private readonly values = new Map<string, PayloadAnyValue>();

  constructor(list: readonly PayloadKeyValue[]) {
    for (const { key, value } of list) {
      if (!this.values.has(key)) this.values.set(key, value);
    }
  }

  has(key: string): boolean {
    return this.values.has(key);
  }

  keys(): IterableIterator<string> {
    return this.values.keys();
  }

  /** The value of a key as it arrived; undefined when the key is absent. */
  raw(key: string): PayloadAnyValue | undefined {
    return this.values.get(key);
  }

  /** A copy with `extra` set: a key the copy already has takes the value of `extra`. */
  with(extra: ReadonlyMap<string, PayloadAnyValue>): Attributes {
    const copy = new Attributes([]);
    for (const [key, value] of this.values) copy.values.set(key, value);
    for (const [key, value] of extra) copy.values.set(key, value);
    return copy;
  }

  string(key: string): string | undefined {
    return this.values.get(key)?.stringValue;
  }

  bool(key: string): boolean | undefined {
    return this.values.get(key)?.boolValue;
  }

  /** Int or double as a number; an int outside the safe range is `undefined`. */
  number(key: string): number | undefined {
    const value = this.values.get(key);
    if (value?.doubleValue !== undefined) return value.doubleValue;
    if (value?.intValue === undefined) return undefined;
    const n = Number(value.intValue);
    return Number.isSafeInteger(n) ? n : undefined;
  }

  /** The `AnyValue` as plain JSON (`stringValue: "a"` becomes `"a"`). */
  json(key: string): JsonValue | undefined {
    const value = this.values.get(key);
    return value === undefined ? undefined : anyValueToJson(value);
  }
}

function anyValueToJson(value: PayloadAnyValue): JsonValue {
  if (value.stringValue !== undefined) return value.stringValue;
  if (value.boolValue !== undefined) return value.boolValue;
  if (value.intValue !== undefined) return value.intValue;
  if (value.doubleValue !== undefined) return value.doubleValue;
  if (value.arrayValue !== undefined) {
    return value.arrayValue.values.map(anyValueToJson);
  }
  if (value.kvlistValue !== undefined) {
    return Object.fromEntries(
      value.kvlistValue.values.map((kv) => [kv.key, anyValueToJson(kv.value)]),
    );
  }
  if (value.bytesValue !== undefined) return value.bytesValue;
  return null;
}

// --- Adapter contract ---

/** What an adapter reads: one span event with its resource and scope (same chain). */
export interface AdapterInput {
  /** `evidence_event.seq` of the span event. */
  seq: number;
  span: SpanPayload;
  resource: ResourcePayload;
  scope: ScopePayload;
  spanAttributes: Attributes;
  resourceAttributes: Attributes;
  /** `received_at` of the span event: the time of a span that carries no timestamps (6-2 T3 note). */
  receivedAt: Date;
}

export type Confidence = "verified" | "declared" | "observed" | "unresolved";
export type SignalKind =
  "S1" | "S2" | "S3" | "S4" | "S5" | "S6" | "S7" | "S8" | "S9" | "S10" | "S11";

/** `method` of a parent stub (see `keys.ts`): a placeholder that any real draft replaces. */
export const STUB_METHOD = "referenced";

/** Where a draft comes from; becomes the provenance columns of the row. */
export interface Provenance {
  confidence: Confidence;
  method: string;
  adapter: string;
  adapterVersion: string;
  /** `evidence_event.seq` values. */
  evidenceSeqs: readonly number[];
}

/**
 * Drafts reference each other by natural key (conversation key, trace id, span id), never by
 * database id: the runner resolves ids when it writes.
 */
export interface AgentDraft {
  serviceName: string;
  name?: string;
  runtime?: string;
  prov: Provenance;
}
export interface PrincipalDraft {
  userRef: string;
  kind?: "human" | "service";
  prov: Provenance;
}
export interface ConversationDraft {
  conversationKey: string;
  /** The conversation's agent is not a draft field: it is derived from the chosen turn (see `store.ts`). */
  userRef?: string;
  /** The declared `ctxflow.conversation.title` (valid by `titleOf`); no gate here, the ingest has it. */
  title?: string;
  firstSeen: Date;
  lastSeen: Date;
  prov: Provenance;
}
export type SpanStatus = "ok" | "error" | "unset";
/** `agent`: AGENT, `invoke_*`, `agent.turn`. `chain`: a CHAIN, a weaker candidate (see `dedup.ts`). */
type TurnKind = "agent" | "chain";
export interface TurnDraft {
  traceId: string;
  /** Span id of the turn span; the stage `dedup` chooses one per trace. */
  rootSpanId: string;
  parentSpanId: string;
  kind: TurnKind;
  conversationKey?: string;
  /** The user the trace names (`user.id`); set by `dedup` from the principal drafts of the trace. */
  userRef?: string;
  /** Span of the step the turn runs in (7-2b); set by `dedup`, absent outside any step. */
  stepSpanRef?: string;
  serviceName?: string;
  startedAt?: Date;
  endedAt?: Date;
  tokensIn?: number;
  tokensOut?: number;
  /**
   * Sub-counts as the span reports them, never summed: cache tokens are part of `tokensIn`,
   * reasoning tokens part of `tokensOut`. Only the span append (`span` row) reads them.
   */
  tokensCacheRead?: number;
  tokensCacheWrite?: number;
  tokensReasoning?: number;
  /** Provider the span names (`gen_ai.provider.name`, `llm.provider`). */
  provider?: string;
  model?: string;
  status?: SpanStatus;
  prov: Provenance;
}
/** `tool`: a tool or function call; `retrieval`: a search that returns documents; `rerank`: a reranker. */
export type ToolKind = "tool" | "retrieval" | "rerank";
export interface ToolCallDraft {
  traceId: string;
  spanRef: string;
  parentSpanId: string;
  toolName: string;
  kind: ToolKind;
  side: "client" | "server";
  /** The side is a default (the span says nothing): `dedup` takes it from the enclosing tool call. */
  sideInferred?: boolean;
  startedAt?: Date;
  endedAt?: Date;
  status?: SpanStatus;
  pairId?: string;
  /** The call crosses a process boundary: a client call that needs a server span as its twin. */
  remote: boolean;
  /** MCP server of a `tools/call` (6-2, D19): the one the span names, "Unknown server" when none; absent for a tool that is not an MCP call. */
  serverName?: string;
  /** `ctxflow.data.operation` of the tool span, valid values only (6-2, D13). */
  declaredOperation?: DeclaredOperation;
  /** Read or write the tool did, observed in its child calls (6-2, D17); set by `dedup`, never by an adapter. */
  access?: OperationAccess;
  /** Root span of the turn the call belongs to; set by `dedup`, never by an adapter. */
  turnSpanRef?: string;
  prov: Provenance;
}
/** An LLM call span (OpenInference `LLM`, OTel GenAI `chat`): its usage feeds the turn. Not stored. */
export interface LlmCallDraft {
  traceId: string;
  spanId: string;
  parentSpanId: string;
  /** What the call is as the adapter says (`chat`, `text_completion`, `generate_content`; `llm` for an OpenInference LLM span). Only the span append reads it. */
  operation?: string;
  model?: string;
  startedAt?: Date;
  endedAt?: Date;
  tokensIn?: number;
  tokensOut?: number;
  /**
   * Sub-counts as the span reports them, never summed: cache tokens are part of `tokensIn`,
   * reasoning tokens part of `tokensOut`. Only the span append (`span` row) reads them.
   */
  tokensCacheRead?: number;
  tokensCacheWrite?: number;
  tokensReasoning?: number;
  /** Provider the span names (`gen_ai.provider.name`, `llm.provider`). */
  provider?: string;
  prov: Provenance;
}
export interface ContextItemDraft {
  traceId: string;
  /** Span id of the tool call that returned the item. */
  toolSpanRef: string;
  rank: number;
  kind: "chunk" | "record" | "resource";
  itemRef: string;
  score?: number;
  declaredC1?: DeclaredC1;
  contentHash?: string;
  /** Plain sha256 text hash of the item as the vector store returned it (`ctxflow.retrieval.item_hashes`). */
  textHash?: string;
  /**
   * False when the item cannot be checked against the index or the source (no id and no text, or
   * declared so by `ctxflow.retrieval.item_verifiable`). Default true.
   */
  verifiable?: boolean;
  /** The item declares a real id (not a key made from its text hash, or from its position). Default true. */
  identified?: boolean;
  /** Root span of the turn of its tool call; set by `dedup`, never by an adapter. */
  turnSpanRef?: string;
  prov: Provenance;
}
/**
 * An `index.change` or `source.version` span the core cannot use: a required attribute is missing
 * or one is invalid. `message` is the attribute key only, never a value (the runner logs it).
 */
export class MalformedObserverSpan extends Error {
  constructor(readonly attribute: string) {
    super(attribute);
    this.name = "MalformedObserverSpan";
  }
}

/** Fields every observer event has (M11): what changed, when it was seen and how to dedupe it. */
export interface ObservedEventDraft {
  /** `ctxflow.observe.event_id`: the idempotency key of the event. */
  eventId: string;
  op: "insert" | "update" | "delete";
  version?: string;
  level: "N1" | "N2";
  /** Time of the poll that saw the change. */
  observedAt: string;
  /** Start of the previous successful poll; the change happened between it and `observedAt`. */
  since?: string;
  pollIntervalS?: number;
  configVersion?: string;
  /** The event belongs to a baseline (the observer had no usable state). */
  resync: boolean;
  /** Who saw the change: the edge `observer`, or the `pipeline` that writes and reads (ADR-013). */
  origin: "observer" | "pipeline";
  prov: Provenance;
}
/** A chunk change seen by the index observer (`index.change`, C4). */
export interface IndexEventDraft extends ObservedEventDraft {
  indexName: string;
  chunkId: string;
  textHash?: string;
  /** C1 keys the span declared about the chunk. */
  sourceId?: string;
  sourceVersion?: string;
  sourceHash?: string;
  idMode?: string;
  chunkerVersion?: string;
  embedModel?: string;
}
/** What a source id names: an original or a row (`source_event.kind`). */
type SourceEventKind = (typeof sourceEvent.$inferSelect)["kind"];
/** A publication of an original seen by the source observer (`source.version`, C6). */
export interface SourceEventDraft extends ObservedEventDraft {
  sourceName: string;
  sourceId: string;
  /** What the id names: an original (`document`) or a row (`record`); items match their own kind. */
  kind: SourceEventKind;
  /** Hash of the original (level N2). */
  sourceHash?: string;
  etag?: string;
  lastModified?: string;
  size?: number;
  /** Trace and span of the `data.write` that reported a record event (6-2); absent for the other events. */
  traceRef?: string;
  spanRef?: string;
  /** The declared data source and the record id of a `record` event, apart: `sourceId` is `<source>/<id>` and cannot be split back. */
  dataSource?: string;
  recordId?: string;
}
/**
 * What an `ingest.chunk`, `ingest.upsert` or `ingest.delete` span says about chunks (ADR-013): the
 * ids (and the text hash of each, same order, `""` where absent) and the C1 and C2 keys the
 * span declares. One span is not enough to derive an index event: the C1 of a written chunk is on
 * the `ingest.chunk` span of its document, the write is the `ingest.upsert` span. `pipeline.ts`
 * joins them per trace.
 */
export interface PipelineSpanDraft {
  kind: "chunk" | "upsert" | "delete";
  traceId: string;
  spanId: string;
  /** Evidence `seq` of the span. */
  seq: number;
  /** End of the span, as the text Postgres reads (microseconds kept). */
  at: string;
  /** Who wrote: the `service.name` of the pipeline. */
  indexName: string;
  ids: string[];
  textHashes: string[];
  sourceId?: string;
  sourceVersion?: string;
  sourceHash?: string;
  idMode?: string;
  chunkerVersion?: string;
  embedModel?: string;
  prov: Provenance;
}
/**
 * An artifact version a step names: its identity `(kind, ref)` and what tells its version (label,
 * else hash). `kind` is `document`, `chunk`, `record`, a kind a client declared, or `''` for a plain
 * value (7-2b), which `artifact_plain_match` matches at read time.
 */
export interface ArtifactRefDraft {
  kind: string;
  /** The id; `boundKeys` bounds it, so it is the stored `artifact_ref`. */
  ref: string;
  /** Declared version label (`source_version`, record version). */
  versionLabel?: string;
  hash?: string;
  /**
   * Place in the list the span declared, empty ids included (a generic step; the position of a pair
   * of an explicit derivation). Absent for the artifacts of an `ingest.*` span: their lists have no gaps.
   * Only the span append (`span_artifact_ref`) reads it.
   */
  slot?: number;
}
/** The pipeline run a step names with its `ctxflow.pipeline.*` keys. */
interface StepPipelineDraft {
  /** The id; `boundKeys` bounds it. */
  ref: string;
  name?: string;
  /** Id of the pipeline that started this one; never `ref` itself. */
  parentRef?: string;
}
/**
 * One span that is a step of the provenance graph (7-1, 7-2b), also when it failed: an `ingest.*` or
 * `data.write` span, or any span with `ctxflow.step.name`. The adapter lists what the span names;
 * `artifacts.ts` turns it into versions and edges. `derivation`: `all` is one input to every output
 * (a split), `pairs` is `output_i <- input_i` (an upsert or an embedding), `explicit` is `pairs`
 * as the span declared them. A failed `ingest.*` keeps its inputs and drops its outputs (it declares
 * none); a failed generic step keeps both (7-2a writes the outputs it produced).
 */
export interface StepDraft {
  kind:
    | "parse"
    | "chunk"
    | "embed"
    | "upsert"
    | "delete"
    | "data-write"
    | "run"
    | "document"
    | "generic";
  traceId: string;
  spanId: string;
  /** `ctxflow.step.name`, else the span name. */
  name: string;
  status: "ok" | "failed";
  /** `ctxflow.step.attempt` when it is an integer from 1. */
  attempt?: number;
  startedAt: Date;
  /** Absent when the span has no end time. */
  endedAt?: Date;
  /** Who wrote: the `service.name`; the namespace of what the step writes. */
  serviceName: string;
  declared: StepDeclared;
  pipeline?: StepPipelineDraft;
  /** Span of the nearest step above in the trace; set by the runner from the span tree. */
  parentSpanId?: string;
  inputs: ArtifactRefDraft[];
  outputs: ArtifactRefDraft[];
  derivation: "all" | "pairs" | "explicit";
  /** `explicit`: the pairs of the span, only those whose two ends are named. */
  pairs?: { input: ArtifactRefDraft; output: ArtifactRefDraft }[];
  /** The document the C1 keys of an `ingest.upsert` name (the unobserved link, ADR-019 rule 5). */
  document?: ArtifactRefDraft;
  prov: Provenance;
}
/**
 * An HTTP, database or MCP call read from one span (6-2). Holds no content: no query text, no URL
 * query or fragment, no arguments. `dedup` (T6) decides turn, tool and model transport; the store (T7)
 * writes `call_operation`. `operation` is the HTTP method, database verb or MCP method.
 */
export interface OperationDraft {
  traceId: string;
  spanRef: string;
  parentSpanId: string;
  /** `service.name` of the emitting service (App calls groups by it). */
  serviceName?: string;
  protocol: "http" | "db" | "mcp";
  side: "client" | "server";
  pairId?: string;
  operation?: string;
  scheme?: string;
  host?: string;
  port?: number;
  /** Real path, table or MCP resource, without query or fragment. */
  target?: string;
  targetTemplate?: string;
  templateDerived: boolean;
  system?: string;
  serverName?: string;
  statusCode?: number;
  status: "ok" | "error";
  declaredOperation?: DeclaredOperation;
  /**
   * `graphql.operation.type` of the span itself, when valid. A GraphQL server span under an HTTP
   * `POST` is another span: `dedup` reads it from the span tree (`SpanInfo.graphqlType`) and derives the access again.
   */
  graphqlType?: "query" | "mutation" | "subscription";
  access: OperationAccess;
  accessBasis: AccessBasis;
  /** MCP protocol method (grouped in the UI, D12). */
  protocolCall: boolean;
  startedAt: Date;
  /** Absent when the span has no end time. */
  endedAt?: Date;
  prov: Provenance;
}
/**
 * An operation after `dedup` (6-2 T6): the draft with the tool call it ran in (`toolSpanRef`, the
 * final span of the tool call; absent: "Outside a tool" or no turn), the model call it is the
 * transport of (`llmCallRef`, R2), and the MCP pair and server of the whole trace.
 */
export interface ResolvedOperation extends OperationDraft {
  toolSpanRef?: string;
  /** Root span of the turn the operation belongs to (its tool call's turn, else the turn above it); absent: no turn. */
  turnSpanRef?: string;
  /** Span of the step the operation ran in (7-2b); absent outside any step. */
  stepSpanRef?: string;
  /** The call this operation is the transport of: the model call (R2), or the MCP call (its tool call span for a `tools/call`). */
  llmCallRef?: string;
  modelTransport: boolean;
  /** The JSON-RPC transport of an MCP call: an HTTP CLIENT call under the client side of one. */
  mcpTransport: boolean;
}

/**
 * A `data.write` span of a trace and the tool call it ran in (6-2 T10): `toolSpanRef` is the final
 * span of the nearest enclosing tool call, absent when the write is outside a tool or the trace has no turn.
 */
export interface RecordWriteLink {
  traceId: string;
  spanRef: string;
  toolSpanRef?: string;
}

/** A signal read from one span (S9 and S10: S1-S6 are derived from the canonical rows, see `signals.ts`). */
export interface SignalDraft {
  signal: SignalKind;
  seenAt: Date;
  prov: Provenance;
}

/** Partial entities from one span, or from a whole trace after the merge. */
export interface Entities {
  agents: AgentDraft[];
  principals: PrincipalDraft[];
  conversations: ConversationDraft[];
  turns: TurnDraft[];
  toolCalls: ToolCallDraft[];
  contextItems: ContextItemDraft[];
  llmCalls: LlmCallDraft[];
  indexEvents: IndexEventDraft[];
  sourceEvents: SourceEventDraft[];
  pipelineSpans: PipelineSpanDraft[];
  steps: StepDraft[];
  operations: OperationDraft[];
  signals: SignalDraft[];
}

/** An empty set of drafts. */
export function emptyEntities(): Entities {
  return {
    agents: [],
    principals: [],
    conversations: [],
    turns: [],
    toolCalls: [],
    contextItems: [],
    llmCalls: [],
    indexEvents: [],
    sourceEvents: [],
    pipelineSpans: [],
    steps: [],
    operations: [],
    signals: [],
  };
}

/** Convention families the registry can detect. */
export type DialectId =
  "ctxflow" | "openinference" | "otel-genai" | "otel-client";

export interface Adapter {
  /** Stored in `adapter`. */
  readonly name: string;
  /** Stored in `adapter_version`; bump it when the output of the adapter changes. */
  readonly version: string;
  readonly dialect: DialectId;
  /** True when the adapter understands this version of the convention (null: not declared). */
  supports(conventionVersion: string | null): boolean;
  /** Pure: no I/O, no clock, no randomness. Returns nothing for spans it does not describe. */
  normalize(input: AdapterInput): Entities;
}
