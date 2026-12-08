import { UNNAMED_TOOL } from "../../../shared/agent-read";
import {
  CONVERSATION_TITLE,
  SEMCONV_VERSION,
  pickC1,
  titleOf,
} from "../../semconv";
import {
  AGENT_TOOL_CALL_SPAN,
  AGENT_TURN_SPAN,
  DATA_WRITE_SPAN,
  CHUNKER_VERSION,
  CHUNKS_IDS,
  CHUNKS_TEXT_HASHES,
  EMBED_MODEL,
  ID_MODE,
  INDEX_CHANGE_SPAN,
  INGEST_CHUNK_SPAN,
  INGEST_DELETE_SPAN,
  INGEST_DOCUMENT_SPAN,
  INGEST_EMBED_SPAN,
  INGEST_PARSE_SPAN,
  INGEST_RUN_SPAN,
  INGEST_UPSERT_SPAN,
  OBSERVE_CHUNK_ID,
  OBSERVE_CONFIG_VERSION,
  OBSERVE_ETAG,
  OBSERVE_EVENT_ID,
  OBSERVE_INDEX,
  OBSERVE_LAST_MODIFIED,
  OBSERVE_LEVEL,
  OBSERVE_OBSERVED_AT,
  OBSERVE_OP,
  OBSERVE_POLL_INTERVAL_S,
  OBSERVE_RESYNC,
  OBSERVE_SINCE,
  OBSERVE_SIZE,
  OBSERVE_SOURCE,
  OBSERVE_TEXT_HASH,
  OBSERVE_VERSION,
  PIPELINE_ID,
  PIPELINE_NAME,
  PIPELINE_PARENT_ID,
  RETRIEVAL_ITEM_HASHES,
  RETRIEVAL_ITEM_IDS,
  RETRIEVAL_ITEM_VERIFIABLE,
  RETRIEVAL_SPAN,
  RETRIEVAL_TOOL,
  SOURCE_HASH,
  SOURCE_ID,
  SOURCE_VERSION,
  SOURCE_VERSION_SPAN,
  STEP_ATTEMPT,
  STEP_NAME,
  STEP_TRUNCATED,
  USAGE_SPAN_NAME,
  DATA_OPERATION,
} from "../../semconv/generated";
import { MCP_TOOL_SPAN_PREFIX } from "../registry";
import { readStepIO } from "../step-span";
import { parseDeclaredOperation } from "../../../shared/operation-access";
import {
  declaredRecords,
  declaresRecordRead,
  recordItems,
} from "../data-records";
import {
  emptyEntities,
  type Adapter,
  type AdapterInput,
  type ArtifactRefDraft,
  type ContextItemDraft,
  type Entities,
  MalformedObserverSpan,
  type IndexEventDraft,
  type ObservedEventDraft,
  type PipelineSpanDraft,
  type SourceEventDraft,
  type Provenance,
  type StepDraft,
  type ToolCallDraft,
} from "../types";
import {
  nanoToDate,
  nanoToTimestamp,
  statusOfCode,
  DERIVED_HASH_PREFIX,
  SHA256_HEX,
  docIndex,
  firstNonEmpty,
  nonEmpty,
  stringifyScalars,
  tokenCount,
  isRemoteCall,
  mcpServerName,
} from "../values";

/**
 * `ctxflow.*` adapter (M06 T3): what `ctxflow-otel` emits and the spike's spans (prefix
 * translated to `ctxflow.`). Names and keys come from the edge semconv registry (`spans.yaml`,
 * `c1`-`c5`). Everything it reads is declared by the emitter, so its
 * confidence is `declared` (§4.3); signals are `observed` (we saw the span).
 *
 * Span -> entity: `agent.turn` turn; `agent.tool_call` client tool call; `mcp.tool {name}` and
 * `tool.{name}` tool calls; a span with `retrieval.documents.{i}.*` that is not a tool call is a
 * `retrieval` tool call (`dedup` joins it to the tool call that encloses it); those keys give
 * the context items of the span's own tool call; `index.change` and
 * `source.version` (M11 T4) the observer events (S9, S10), see `addObserverEvent`.
 * Pure: one span in, drafts out. Empty strings count as absent for every key.
 */
const NAME = "ctxflow";
// 12: context items carry `source_key` (M12); 13: `ingest.*` spans (pipeline events) and the read-side
// item identity of ADR-013 (item ids, hashes, verifiable); the new version replays the ledger.
// 14: S6 `content_hash` is the plain item hash (`item_hashes`, else the one the ingest derived from the text).
// 15: C7 `ctxflow.data.*` give `record` items (6-1) and the tool call of a record read is a retrieval.
// 17: an `mcp.tool` span names its server (6-2, D19).
// 18: a tool span with no name is the tool call "unknown"; a tool span carries `ctxflow.data.operation` (6-2, R5, D13).
// 19: a `data.write` record event carries its trace and span (6-2 T10).
// 20: a tool that returns C7 records and has no child operation is observed `read` (6-2, D17).
// 21: `dedup` counts a sub-tool in its parent's access and never folds two unnamed tools together (6-2 review).
// 22: a `record` event carries its data source and record id apart (6-2 review).
// 23: `ingest.*` and `data.write` spans give a step of the provenance graph, also when they failed (7-1).
// 24: a step gives the edges input -> step, step -> output and the pair, an artifact declares its namespaces only from the writer, a resent span is one step (7-1 review).
// 25: any span with `ctxflow.step.name` is a step with its pipeline, attempt and artifacts, `ingest.run` and `ingest.document` are steps (7-2b).
const VERSION = "25";

/** OTLP status code ERROR. */
const SPAN_STATUS_ERROR = 2;

/** OTLP `SpanKind` values. */
const SPAN_KIND_SERVER = 2;
const SPAN_KIND_CLIENT = 3;

/** Generic tool span of the examples (`tool.lookup`); not in the registry. */
const TOOL_SPAN_PREFIX = "tool.";
const ACTION_PREFIX = "ctxflow.action.";
const USAGE_PREFIX = "ctxflow.usage.";

const DOC_KEY =
  /^retrieval\.documents\.([^.]+)\.document\.(id|score|metadata)$/;
const DOC_CONTENT_KEY = /^retrieval\.documents\.([^.]+)\.document\.content$/;

/** `OK`/`ERROR` as `ctxflow.tool.status` and `ctxflow.action.status` declare it. */
function declaredStatus(value: string | undefined): "ok" | "error" | undefined {
  const v = value?.toLowerCase();
  return v === "ok" || v === "error" ? v : undefined;
}

/** Metadata of a document: a JSON string (OpenInference) or a key-value list. */
function metadataObject(value: unknown): Record<string, string> | undefined {
  if (typeof value === "string") {
    try {
      return stringifyScalars(JSON.parse(value));
    } catch {
      return undefined;
    }
  }
  return stringifyScalars(value);
}

interface DocumentKeys {
  indexes: number[];
  hashes: Map<number, string>;
}

/** Document indexes named by the keys of a span (bounded by `docIndex`) and their content hashes. */
function documentKeys(a: AdapterInput["spanAttributes"]): DocumentKeys {
  const indexes = new Set<number>();
  const hashes = new Map<number, string>();
  for (const key of a.keys()) {
    const doc = DOC_KEY.exec(key)?.[1];
    if (doc !== undefined) {
      const i = docIndex(doc);
      if (i !== undefined) indexes.add(i);
      continue;
    }
    if (!key.startsWith(DERIVED_HASH_PREFIX)) continue;
    const content = DOC_CONTENT_KEY.exec(
      key.slice(DERIVED_HASH_PREFIX.length),
    )?.[1];
    const i = content === undefined ? undefined : docIndex(content);
    const hash = i === undefined ? undefined : a.string(key);
    if (i !== undefined && hash !== undefined && SHA256_HEX.test(hash)) {
      hashes.set(i, hash);
    }
  }
  return { indexes: [...indexes].sort((x, y) => x - y), hashes };
}

/** The members of a list attribute as they came (empty when it is not a list): positions matter. */
function rawList(a: AdapterInput["spanAttributes"], key: string): unknown[] {
  const value = a.json(key);
  return Array.isArray(value) ? value : [];
}

/** What a span is, from its name and keys. */
interface Shape {
  isTurn: boolean;
  isUsage: boolean;
  hasAction: boolean;
  /** Tool name when the span is a tool call. */
  tool?: string;
  /** True when the tool name came from an attribute (not from the span name). */
  toolDeclared: boolean;
  isClientName: boolean;
  isMcpTool: boolean;
}

function shapeOf(input: AdapterInput): Shape {
  const { span, spanAttributes: a } = input;
  const keys = [...a.keys()];
  const isClientName = span.name === AGENT_TOOL_CALL_SPAN;
  const isMcpTool = span.name.startsWith(MCP_TOOL_SPAN_PREFIX);
  const isDotTool = span.name.startsWith(TOOL_SPAN_PREFIX);
  const hasAction = keys.some((k) => k.startsWith(ACTION_PREFIX));
  // Tool name: declared attribute first, else the suffix of the span name.
  const declaredTool = firstNonEmpty(
    a.string("tool.name"),
    a.string("gen_ai.tool.name"),
  );
  let prefix: string | undefined;
  if (isMcpTool) prefix = MCP_TOOL_SPAN_PREFIX;
  else if (isDotTool) prefix = TOOL_SPAN_PREFIX;
  const named =
    prefix === undefined ? undefined : nonEmpty(span.name.slice(prefix.length));
  // A tool span that names no tool is still a tool call, "unknown" (6-2, R5); one that carries
  // retrieval evidence stays the retrieval it was.
  const unnamed =
    declaredTool === undefined &&
    named === undefined &&
    (isClientName || isMcpTool || isDotTool) &&
    documentKeys(a).indexes.length === 0 &&
    itemIdentityOf(a) === undefined &&
    !declaresRecordRead(a);
  const tool = declaredTool ?? named ?? (unnamed ? UNNAMED_TOOL : undefined);
  const isToolCall =
    tool !== undefined && (isClientName || isMcpTool || isDotTool || hasAction);
  return {
    isTurn: span.name === AGENT_TURN_SPAN,
    isUsage:
      span.name === USAGE_SPAN_NAME ||
      keys.some((k) => k.startsWith(USAGE_PREFIX)),
    hasAction,
    ...(isToolCall ? { tool } : {}),
    toolDeclared: declaredTool !== undefined,
    isClientName,
    isMcpTool,
  };
}

/**
 * Side of a tool call: `agent.tool_call` and `mcp.tool` say it; a `tool.{name}` span or an
 * action span takes it from its kind, and an INTERNAL one is server only with `ctxflow.action.*`.
 */
function sideOf(shape: Shape, spanKind: number): "client" | "server" {
  if (shape.isClientName) return "client";
  if (shape.isMcpTool || spanKind === SPAN_KIND_SERVER) return "server";
  if (spanKind === SPAN_KIND_CLIENT) return "client";
  return shape.hasAction ? "server" : "client";
}

/** Per-span state shared by the steps of `normalize`. */
interface Ctx {
  input: AdapterInput;
  out: Entities;
  prov: Provenance;
  nameProv: Provenance;
  startedAt: Date;
  endedAt: Date;
  shape: Shape;
  agentKey: string | undefined;
}

/** Agent, principal and conversation of the span; S2. */
function addIdentity(ctx: Ctx): string | undefined {
  const { out, prov, startedAt, endedAt, agentKey } = ctx;
  const a = ctx.input.spanAttributes;
  if (agentKey !== undefined) {
    const runtime = nonEmpty(a.string("ctxflow.agent.backend"));
    out.agents.push({
      serviceName: agentKey,
      ...(runtime === undefined ? {} : { runtime }),
      prov,
    });
  }
  const userId = nonEmpty(a.string("user.id"));
  if (userId !== undefined) out.principals.push({ userRef: userId, prov });
  const conversationKey = firstNonEmpty(
    a.string("gen_ai.conversation.id"),
    a.string("session.id"),
  );
  if (conversationKey !== undefined) {
    const title = titleOf(a.string(CONVERSATION_TITLE));
    out.conversations.push({
      conversationKey,
      ...(userId === undefined ? {} : { userRef: userId }),
      ...(title === undefined ? {} : { title }),
      firstSeen: startedAt,
      lastSeen: endedAt,
      prov,
    });
  }
  return conversationKey;
}

function addTurn(ctx: Ctx, conversationKey: string | undefined): void {
  const { span, spanAttributes: a } = ctx.input;
  const tokensIn = tokenCount(a.number("gen_ai.usage.input_tokens"));
  const tokensOut = tokenCount(a.number("gen_ai.usage.output_tokens"));
  const model = firstNonEmpty(
    a.string("gen_ai.response.model"),
    a.string("gen_ai.request.model"),
  );
  ctx.out.turns.push({
    traceId: span.traceId,
    rootSpanId: span.spanId,
    parentSpanId: span.parentSpanId,
    kind: "agent",
    ...(conversationKey === undefined ? {} : { conversationKey }),
    ...(ctx.agentKey === undefined ? {} : { serviceName: ctx.agentKey }),
    startedAt: ctx.startedAt,
    endedAt: ctx.endedAt,
    ...(tokensIn === undefined ? {} : { tokensIn }),
    ...(tokensOut === undefined ? {} : { tokensOut }),
    ...(model === undefined ? {} : { model }),
    status: statusOfCode(span.status.code),
    prov: ctx.nameProv,
  });
}

/** A tool call (or, with `kind` retrieval, a retrieval) written by this span. */
function toolCallOf(
  ctx: Ctx,
  fields: Pick<ToolCallDraft, "toolName" | "kind" | "side" | "status" | "prov">,
): ToolCallDraft {
  const { span } = ctx.input;
  const declared = parseDeclaredOperation(
    nonEmpty(ctx.input.spanAttributes.string(DATA_OPERATION)),
  );
  // An `mcp.tool` span is the server side of an MCP call: it names its server (6-2, D19).
  const serverName = ctx.shape.isMcpTool
    ? mcpServerName(
        "server",
        nonEmpty(ctx.input.resourceAttributes.string("service.name")),
        undefined,
        undefined,
      )
    : undefined;
  return {
    traceId: span.traceId,
    spanRef: span.spanId,
    parentSpanId: span.parentSpanId,
    startedAt: ctx.startedAt,
    endedAt: ctx.endedAt,
    remote:
      ctx.shape.isClientName ||
      ctx.shape.isMcpTool ||
      isRemoteCall(span.kind, ctx.input.spanAttributes.keys()),
    ...(serverName === undefined ? {} : { serverName }),
    ...(declared === undefined ? {} : { declaredOperation: declared }),
    ...fields,
  };
}

/**
 * Tool call of a tool span. No `pair_id`: client and server spans of one call are paired by
 * `dedup`, which sees the whole trace.
 */
function addTool(ctx: Ctx, tool: string): void {
  const { span, spanAttributes: a } = ctx.input;
  const side = sideOf(ctx.shape, span.kind);
  const declared = declaredStatus(
    a.string(
      side === "client" ? "ctxflow.tool.status" : "ctxflow.action.status",
    ),
  );
  ctx.out.toolCalls.push(
    toolCallOf(ctx, {
      toolName: tool,
      // A tool whose result lists retrieved items (remote retrieval, e.g. an MCP search tool).
      kind:
        a.bool(RETRIEVAL_TOOL) === true || declaresRecordRead(a)
          ? "retrieval"
          : "tool",
      side,
      status: declared ?? statusOfCode(span.status.code),
      prov: ctx.shape.toolDeclared ? ctx.prov : ctx.nameProv,
    }),
  );
}

/**
 * Read-side item identity of ADR-013: `ctxflow.retrieval.item_ids`, `item_hashes` and
 * `item_verifiable`, one member per item the vector store returned (same order, `""` where the
 * item had none). Undefined when the span does not carry the id list.
 */
interface ItemIdentity {
  ids: string[];
  hashes: string[];
  verifiable: (boolean | undefined)[];
}

function itemIdentityOf(
  a: AdapterInput["spanAttributes"],
): ItemIdentity | undefined {
  if (!a.has(RETRIEVAL_ITEM_IDS)) return undefined;
  const text = (key: string): string[] =>
    rawList(a, key).map((v) => (typeof v === "string" ? v : ""));
  return {
    ids: text(RETRIEVAL_ITEM_IDS),
    hashes: text(RETRIEVAL_ITEM_HASHES),
    verifiable: rawList(a, RETRIEVAL_ITEM_VERIFIABLE).map((v) =>
      typeof v === "boolean" ? v : undefined,
    ),
  };
}

/** The key of an item: its id, else its text hash, else its place in the span. */
function itemRefOf(
  id: string | undefined,
  textHash: string | undefined,
  spanId: string,
  position: number,
): string {
  if (id !== undefined) return id;
  if (textHash !== undefined) return `hash:${textHash}`;
  return `unverifiable:${spanId}:${position}`;
}

/** S6 hash of an item: the `item_hashes` member when it is a sha256, else the one the ingest derived. */
function contentHashOf(
  textHash: string | undefined,
  derived: string | undefined,
): string | undefined {
  return textHash !== undefined && SHA256_HEX.test(textHash)
    ? textHash
    : derived;
}

/** The item at position `j` of the span, or undefined when it declares no id and there is no identity list. */
function itemAt(
  ctx: Ctx,
  docs: DocumentKeys,
  identity: ItemIdentity | undefined,
  j: number,
  aligned: boolean,
): ContextItemDraft | undefined {
  const { span, spanAttributes: a } = ctx.input;
  const i = aligned ? docs.indexes[j] : undefined;
  const base =
    i === undefined ? undefined : `retrieval.documents.${i}.document`;
  const id = nonEmpty(identity?.ids[j] ?? a.string(`${base}.id`));
  if (identity === undefined && id === undefined) return undefined;
  const textHash = nonEmpty(identity?.hashes[j]);
  const score = base === undefined ? undefined : a.number(`${base}.score`);
  const metadata =
    base === undefined ? undefined : metadataObject(a.json(`${base}.metadata`));
  const c1 = pickC1(metadata);
  const contentHash = contentHashOf(
    textHash,
    i === undefined ? undefined : docs.hashes.get(i),
  );
  const verifiable =
    (id !== undefined || textHash !== undefined) &&
    identity?.verifiable[j] !== false;
  return {
    traceId: span.traceId,
    toolSpanRef: span.spanId,
    rank: i ?? j,
    kind: "chunk",
    itemRef: itemRefOf(id, textHash, span.spanId, j),
    ...(score === undefined ? {} : { score }),
    ...(c1 === undefined ? {} : { declaredC1: c1 }),
    ...(contentHash === undefined ? {} : { contentHash }),
    ...(textHash === undefined ? {} : { textHash }),
    ...(verifiable ? {} : { verifiable: false }),
    ...(id === undefined ? { identified: false } : {}),
    prov: ctx.prov,
  };
}

/**
 * Context items of the documents of the span, on the span's own tool call. With the identity
 * lists every member is an item (the ones with no id too); the document keys give the rank,
 * score and C1 when they list the same documents (same count).
 */
function addItems(ctx: Ctx, docs: DocumentKeys): void {
  const identity = itemIdentityOf(ctx.input.spanAttributes);
  const count = identity?.ids.length ?? docs.indexes.length;
  const aligned = identity === undefined || docs.indexes.length === count;
  for (let j = 0; j < count; j += 1) {
    const item = itemAt(ctx, docs, identity, j, aligned);
    if (item !== undefined) ctx.out.contextItems.push(item);
  }
}

/** Calendar date and time with an explicit offset (`Z` or `+hh:mm`), as the edge writes them. */
const RFC3339 =
  /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})$/;

/**
 * An RFC 3339 attribute as the text Postgres reads (`timestamptz` keeps the microseconds a JS
 * `Date` would cut). Undefined when absent or empty; a present value that is not a valid
 * timestamp with an explicit offset makes the span malformed.
 */
function timestampOf(
  a: AdapterInput["spanAttributes"],
  key: string,
): string | undefined {
  const text = nonEmpty(a.string(key));
  if (text === undefined) return undefined;
  if (!RFC3339.test(text) || Number.isNaN(new Date(text).getTime())) {
    throw new MalformedObserverSpan(key);
  }
  return text;
}

/** A required attribute of an observer span; a missing one makes the event malformed. */
function required(a: AdapterInput["spanAttributes"], key: string): string {
  const value = nonEmpty(a.string(key));
  if (value === undefined) throw new MalformedObserverSpan(key);
  return value;
}

/** A required attribute whose value must be one of `allowed`. */
function oneOf<T extends string>(
  a: AdapterInput["spanAttributes"],
  key: string,
  allowed: readonly T[],
): T {
  const value = required(a, key);
  const found = allowed.find((v) => v === value);
  if (found === undefined) throw new MalformedObserverSpan(key);
  return found;
}

/** A number attribute that must pass `valid`; undefined when absent, malformed when present and not valid. */
function numberOf(
  a: AdapterInput["spanAttributes"],
  key: string,
  valid: (n: number) => boolean,
): number | undefined {
  if (!a.has(key)) return undefined;
  const n = a.number(key);
  if (n === undefined || !valid(n)) throw new MalformedObserverSpan(key);
  return n;
}

/** The fields every observer event has; throws when a required one is missing or invalid. */
function observedCommon(ctx: Ctx): ObservedEventDraft {
  const a = ctx.input.spanAttributes;
  const op = oneOf(a, OBSERVE_OP, ["insert", "update", "delete"] as const);
  const level = oneOf(a, OBSERVE_LEVEL, ["N1", "N2"] as const);
  const observedAt = timestampOf(a, OBSERVE_OBSERVED_AT);
  if (observedAt === undefined) {
    throw new MalformedObserverSpan(OBSERVE_OBSERVED_AT);
  }
  const draft: ObservedEventDraft = {
    origin: "observer",
    eventId: required(a, OBSERVE_EVENT_ID),
    op,
    level,
    observedAt,
    resync: a.bool(OBSERVE_RESYNC) === true,
    prov: ctx.prov,
  };
  const version = nonEmpty(a.string(OBSERVE_VERSION));
  if (version !== undefined) draft.version = version;
  const since = timestampOf(a, OBSERVE_SINCE);
  if (since !== undefined) draft.since = since;
  const pollIntervalS = numberOf(
    a,
    OBSERVE_POLL_INTERVAL_S,
    (n) => Number.isFinite(n) && n > 0,
  );
  if (pollIntervalS !== undefined) draft.pollIntervalS = pollIntervalS;
  const configVersion = nonEmpty(a.string(OBSERVE_CONFIG_VERSION));
  if (configVersion !== undefined) draft.configVersion = configVersion;
  return draft;
}

function indexEventOf(ctx: Ctx): IndexEventDraft {
  const a = ctx.input.spanAttributes;
  const draft: IndexEventDraft = {
    ...observedCommon(ctx),
    indexName: required(a, OBSERVE_INDEX),
    chunkId: required(a, OBSERVE_CHUNK_ID),
  };
  const fields = [
    ["textHash", OBSERVE_TEXT_HASH],
    ["sourceId", SOURCE_ID],
    ["sourceVersion", SOURCE_VERSION],
    ["sourceHash", SOURCE_HASH],
    ["idMode", ID_MODE],
    ["chunkerVersion", CHUNKER_VERSION],
    ["embedModel", EMBED_MODEL],
  ] as const;
  for (const [field, key] of fields) {
    const value = nonEmpty(a.string(key));
    if (value !== undefined) draft[field] = value;
  }
  return draft;
}

function sourceEventOf(ctx: Ctx): SourceEventDraft {
  const a = ctx.input.spanAttributes;
  const draft: SourceEventDraft = {
    ...observedCommon(ctx),
    sourceName: required(a, OBSERVE_SOURCE),
    sourceId: required(a, SOURCE_ID),
    kind: "document",
  };
  const sourceHash = nonEmpty(a.string(SOURCE_HASH));
  if (sourceHash !== undefined) draft.sourceHash = sourceHash;
  const etag = nonEmpty(a.string(OBSERVE_ETAG));
  if (etag !== undefined) draft.etag = etag;
  const lastModified = timestampOf(a, OBSERVE_LAST_MODIFIED);
  if (lastModified !== undefined) draft.lastModified = lastModified;
  const size = numberOf(
    a,
    OBSERVE_SIZE,
    (n) => Number.isSafeInteger(n) && n >= 0,
  );
  if (size !== undefined) draft.size = size;
  return draft;
}

/**
 * Observer event (M11 T4) of an `index.change` or `source.version` span: one draft, plus S9 or
 * S10. The span is the evidence: the signal is read from it, like S7. The fields the core cannot
 * do without (name, key, `op`, `level`, `observed_at`, `event_id`) must be there and valid: a
 * span that misses one throws, the runner logs it with its `seq` and counts it
 * (`adapter_failures`) and the chain goes on, so a malformed event is never a row or a crash.
 */
function addObserverEvent(ctx: Ctx, isIndex: boolean): void {
  if (isIndex) ctx.out.indexEvents.push(indexEventOf(ctx));
  else ctx.out.sourceEvents.push(sourceEventOf(ctx));
  ctx.out.signals.push({
    signal: isIndex ? "S9" : "S10",
    seenAt: ctx.startedAt,
    prov: { ...ctx.prov, confidence: "observed", method: "span" },
  });
}

/** The keys `ingest.*` spans declare about a document and its chunks. */
function ingestKeys(a: AdapterInput["spanAttributes"]) {
  return {
    sourceId: nonEmpty(a.string(SOURCE_ID)),
    sourceVersion: nonEmpty(a.string(SOURCE_VERSION)),
    sourceHash: nonEmpty(a.string(SOURCE_HASH)),
    idMode: nonEmpty(a.string(ID_MODE)),
    chunkerVersion: nonEmpty(a.string(CHUNKER_VERSION)),
    embedModel: nonEmpty(a.string(EMBED_MODEL)),
  };
}

/** The C1 and C2 keys of an ingestion span as a step keeps them. */
function ingestDeclared(
  keys: ReturnType<typeof ingestKeys>,
): Record<string, string | undefined> {
  return {
    source_id: keys.sourceId,
    source_version: keys.sourceVersion,
    source_hash: keys.sourceHash,
    id_mode: keys.idMode,
    chunker_version: keys.chunkerVersion,
    embed_model: keys.embedModel,
  };
}

/** What the writer calls itself: the `service.name` of the pipeline (the name of its index and sources). */
function writerName(ctx: Ctx): string {
  return (
    nonEmpty(ctx.input.resourceAttributes.string("service.name")) ?? "pipeline"
  );
}

/**
 * Pipeline events of ADR-013 from an `ingest.*` span, instead of an observer polling the
 * customer's systems. `ingest.parse` is the read of the original: the version in force now, with
 * C1, on every run (changed or not): a source event, plus S10. `ingest.upsert` and
 * `ingest.delete` write and delete chunks by id, plus S9; `ingest.chunk` only says which C1 and
 * ids a document's chunks have: `pipeline.ts` joins them per trace. Times are the end of the
 * span (the read or the write was done).
 */
function addIngestSpan(ctx: Ctx): void {
  const { span } = ctx.input;
  const keys = ingestKeys(ctx.input.spanAttributes);
  addStep(ctx, ingestStep(ctx, keys), ingestDeclared(keys));
  // A parse, write or delete that failed changed nothing: it is no event.
  if (
    span.name !== INGEST_CHUNK_SPAN &&
    span.status.code === SPAN_STATUS_ERROR
  ) {
    return;
  }
  const prov: Provenance = {
    ...ctx.prov,
    confidence: "observed",
    method: "ingest-span",
  };
  if (span.name === INGEST_PARSE_SPAN) {
    addSourceEvent(ctx, keys, prov, "update");
    return;
  }
  const kind = CHUNK_SPAN_KINDS[span.name];
  if (kind === undefined) return;
  // The pipeline removed a document from the index because the source no longer has it.
  if (kind === "delete" && !namesChunks(ctx)) {
    addSourceEvent(ctx, keys, prov, "delete");
  }
  addPipelineSpan(ctx, kind, keys, prov);
}

/** What a step takes and gives; `addStep` adds the fields every step has. */
type StepShape = Pick<StepDraft, "kind" | "inputs" | "outputs" | "derivation"> &
  Partial<Pick<StepDraft, "document" | "pairs">>;

/** The pipeline run the keys of a step span name; none without an id. A parent that is the pipeline itself is no parent. */
function pipelineOf(
  a: AdapterInput["spanAttributes"],
): StepDraft["pipeline"] | undefined {
  const ref = nonEmpty(a.string(PIPELINE_ID));
  if (ref === undefined) return undefined;
  const name = nonEmpty(a.string(PIPELINE_NAME));
  const parent = nonEmpty(a.string(PIPELINE_PARENT_ID));
  return {
    ref,
    ...(name === undefined ? {} : { name }),
    ...(parent === undefined || parent === ref ? {} : { parentRef: parent }),
  };
}

/** Largest `step.attempt` the integer column stores. */
const MAX_ATTEMPT = 2_147_483_647;

/**
 * `ctxflow.step.attempt` when it is a whole number from 1 that fits the column. A whole number
 * above the column range is not stored and its key is reported in `ignored`.
 */
export function attemptOf(a: AdapterInput["spanAttributes"]): {
  attempt?: number;
  ignored: string[];
} {
  const n = a.number(STEP_ATTEMPT);
  if (n === undefined || !Number.isSafeInteger(n) || n < 1)
    return { ignored: [] };
  return n > MAX_ATTEMPT
    ? { ignored: [STEP_ATTEMPT] }
    : { attempt: n, ignored: [] };
}

/**
 * Adds the step of the provenance graph the span is (7-1, 7-2b), also when it failed. The name is
 * `ctxflow.step.name`, else the span name; the pipeline and the attempt come from the span's own keys.
 */
function addStep(
  ctx: Ctx,
  step: StepShape,
  declared: Readonly<Record<string, string | boolean | string[] | undefined>>,
): void {
  const { span, spanAttributes: a } = ctx.input;
  const pipeline = pipelineOf(a);
  const { attempt, ignored: attemptIgnored } = attemptOf(a);
  const ignored =
    attemptIgnored.length === 0
      ? declared
      : {
          ...declared,
          ignored: [
            ...(Array.isArray(declared["ignored"]) ? declared["ignored"] : []),
            ...attemptIgnored,
          ],
        };
  ctx.out.steps.push({
    ...step,
    traceId: span.traceId,
    spanId: span.spanId,
    name: nonEmpty(a.string(STEP_NAME)) ?? span.name,
    status: span.status.code === SPAN_STATUS_ERROR ? "failed" : "ok",
    ...(attempt === undefined ? {} : { attempt }),
    startedAt: ctx.startedAt,
    ...(BigInt(span.endTimeUnixNano) === 0n ? {} : { endedAt: ctx.endedAt }),
    serviceName: writerName(ctx),
    declared: Object.fromEntries(
      Object.entries(ignored).filter(
        (e): e is [string, string | boolean | string[]] => e[1] !== undefined,
      ),
    ),
    ...(pipeline === undefined ? {} : { pipeline }),
    prov: { ...ctx.prov, confidence: "observed", method: "ingest-span" },
  });
}

/**
 * An `ingest.run` or `ingest.document` span is a step without artifacts; any other span with
 * `ctxflow.step.name` is a generic step. A span that is neither adds nothing.
 */
function addOtherStep(ctx: Ctx): void {
  const { span, spanAttributes: a } = ctx.input;
  if (span.name === INGEST_RUN_SPAN || span.name === INGEST_DOCUMENT_SPAN) {
    addStep(
      ctx,
      {
        kind: span.name === INGEST_RUN_SPAN ? "run" : "document",
        inputs: [],
        outputs: [],
        derivation: "all",
      },
      ingestDeclared(ingestKeys(a)),
    );
  } else if (nonEmpty(a.string(STEP_NAME)) !== undefined) {
    addGenericStep(ctx);
  }
}

/**
 * A span with `ctxflow.step.name` that is not an `ingest.*` or `data.write` span: a generic step
 * (7-2a). The inputs, outputs and derivation come from its parallel lists (`step-span.ts`);
 * `truncated` and the lists left out are kept in `declared`.
 */
function addGenericStep(ctx: Ctx): void {
  const io = readStepIO(ctx.input.spanAttributes);
  addStep(
    ctx,
    {
      kind: "generic",
      inputs: io.inputs,
      outputs: io.outputs,
      derivation: io.derivation,
      pairs: io.pairs,
    },
    {
      ...(ctx.input.spanAttributes.bool(STEP_TRUNCATED) === true
        ? { truncated: true }
        : {}),
      ...(io.ignored.length > 0 ? { ignored: io.ignored } : {}),
    },
  );
}

/** The document a span names by its C1 keys; its version is the label, else the hash. */
function documentRefOf(
  keys: ReturnType<typeof ingestKeys>,
): ArtifactRefDraft | undefined {
  if (keys.sourceId === undefined) return undefined;
  return {
    kind: "document",
    ref: keys.sourceId,
    ...(keys.sourceVersion === undefined
      ? {}
      : { versionLabel: keys.sourceVersion }),
    ...(keys.sourceHash === undefined ? {} : { hash: keys.sourceHash }),
  };
}

/** The chunks a span lists: each valid id once (the first wins), with its text hash by position. */
function chunkRefsOf(a: AdapterInput["spanAttributes"]): ArtifactRefDraft[] {
  const hashes = rawList(a, CHUNKS_TEXT_HASHES);
  const seen = new Set<string>();
  const refs: ArtifactRefDraft[] = [];
  rawList(a, CHUNKS_IDS).forEach((id, i) => {
    if (typeof id !== "string" || id === "" || seen.has(id)) return;
    seen.add(id);
    const hash = hashes[i];
    refs.push({
      kind: "chunk",
      ref: id,
      ...(typeof hash === "string" && hash !== "" ? { hash } : {}),
    });
  });
  return refs;
}

/** What each `ingest.*` span takes and gives (ADR-019, 7-1 "Qué step da cada span"). */
function ingestStep(ctx: Ctx, keys: ReturnType<typeof ingestKeys>): StepShape {
  const document = documentRefOf(keys);
  const chunks = chunkRefsOf(ctx.input.spanAttributes);
  const none: Pick<StepShape, "inputs" | "outputs" | "derivation"> = {
    inputs: [],
    outputs: [],
    derivation: "all",
  };
  switch (ctx.input.span.name) {
    case INGEST_PARSE_SPAN:
      return {
        ...none,
        kind: "parse",
        outputs: document === undefined ? [] : [document],
      };
    case INGEST_CHUNK_SPAN:
      return {
        ...none,
        kind: "chunk",
        inputs: document === undefined ? [] : [document],
        outputs: chunks,
      };
    case INGEST_EMBED_SPAN:
      return {
        kind: "embed",
        inputs: chunks,
        outputs: chunks,
        derivation: "pairs",
      };
    case INGEST_UPSERT_SPAN:
      return {
        kind: "upsert",
        inputs: chunks,
        outputs: chunks,
        derivation: "pairs",
        ...(document === undefined ? {} : { document }),
      };
    default:
      return {
        ...none,
        kind: "delete",
        inputs:
          chunks.length > 0 || document === undefined ? chunks : [document],
      };
  }
}

/** Kind of the spans that name chunks. */
const CHUNK_SPAN_KINDS: Readonly<
  Record<string, PipelineSpanDraft["kind"] | undefined>
> = {
  [INGEST_CHUNK_SPAN]: "chunk",
  [INGEST_UPSERT_SPAN]: "upsert",
  [INGEST_DELETE_SPAN]: "delete",
};

/** The span lists chunk ids (a delete of chunks, not of a whole document). */
function namesChunks(ctx: Ctx): boolean {
  return rawList(ctx.input.spanAttributes, CHUNKS_IDS).some(
    (v) => typeof v === "string" && v !== "",
  );
}

/** A source event (and S10) from the C1 of an `ingest.parse` or `ingest.delete` span. */
function addSourceEvent(
  ctx: Ctx,
  keys: ReturnType<typeof ingestKeys>,
  prov: Provenance,
  op: "update" | "delete",
): void {
  const { span } = ctx.input;
  const { sourceId, sourceVersion, sourceHash } = keys;
  if (sourceId === undefined) return;
  if (
    op === "update" &&
    sourceVersion === undefined &&
    sourceHash === undefined
  ) {
    return;
  }
  const withHash = op === "update" && sourceHash !== undefined;
  ctx.out.sourceEvents.push({
    eventId: `pipeline:${span.traceId}:${span.spanId}${op === "delete" ? ":delete" : ""}`,
    op,
    level: withHash ? "N2" : "N1",
    observedAt: nanoToTimestamp(span.endTimeUnixNano, 1),
    resync: false,
    origin: "pipeline",
    sourceName: writerName(ctx),
    sourceId,
    kind: "document",
    ...(sourceVersion === undefined ? {} : { version: sourceVersion }),
    ...(withHash ? { sourceHash } : {}),
    prov,
  });
  ctx.out.signals.push({ signal: "S10", seenAt: ctx.endedAt, prov });
}

/**
 * Record write of a `data.write` span (D18): the writer declares the new version of the records
 * it changed, as a list like a read does. One `record` source event per valid id (the id rules of
 * a read, `data-records.ts`), plus S10 for each. No hash, so the version decides. A write that
 * failed changed nothing: it is no event.
 */
function addRecordWrite(ctx: Ctx): void {
  const { span, spanAttributes: a } = ctx.input;
  const declared = declaredRecords(a);
  addStep(
    ctx,
    {
      kind: "data-write",
      inputs: [],
      outputs:
        declared === null
          ? []
          : declared.records.map((r) => ({
              kind: "record",
              ref: `${declared.source}/${r.id}`,
              ...(r.version === undefined ? {} : { versionLabel: r.version }),
            })),
      derivation: "all",
    },
    {},
  );
  if (span.status.code === SPAN_STATUS_ERROR) return;
  if (declared === null) return;
  const prov: Provenance = {
    ...ctx.prov,
    confidence: "observed",
    method: "data-write-span",
  };
  const observedAt = nanoToTimestamp(span.endTimeUnixNano, 1);
  for (const { id, version } of declared.records) {
    ctx.out.sourceEvents.push({
      eventId: `pipeline:${span.traceId}:${span.spanId}:${id}`,
      op: "update",
      level: "N1",
      observedAt,
      resync: false,
      origin: "pipeline",
      sourceName: writerName(ctx),
      sourceId: `${declared.source}/${id}`,
      kind: "record",
      traceRef: span.traceId,
      spanRef: span.spanId,
      dataSource: declared.source,
      recordId: id,
      ...(version === undefined ? {} : { version }),
      prov,
    });
    ctx.out.signals.push({ signal: "S10", seenAt: ctx.endedAt, prov });
  }
}

/** The ids (and text hashes) a chunk, upsert or delete span names, for the per-trace join. */
function addPipelineSpan(
  ctx: Ctx,
  kind: PipelineSpanDraft["kind"],
  keys: ReturnType<typeof ingestKeys>,
  prov: Provenance,
): void {
  const { span, spanAttributes: a } = ctx.input;
  const text = (key: string): string[] =>
    rawList(a, key).map((v) => (typeof v === "string" ? v : ""));
  const ids = text(CHUNKS_IDS);
  if (ids.every((id) => id === "")) return;
  ctx.out.pipelineSpans.push({
    kind,
    traceId: span.traceId,
    spanId: span.spanId,
    seq: ctx.input.seq,
    at: nanoToTimestamp(span.endTimeUnixNano, 1),
    indexName: writerName(ctx),
    ids,
    textHashes: text(CHUNKS_TEXT_HASHES),
    ...Object.fromEntries(
      Object.entries(keys).filter(([, v]) => v !== undefined),
    ),
    prov,
  });
  if (kind !== "chunk") {
    ctx.out.signals.push({ signal: "S9", seenAt: ctx.endedAt, prov });
  }
}

const INGEST_WRITE_SPANS: ReadonlySet<string> = new Set([
  INGEST_PARSE_SPAN,
  INGEST_CHUNK_SPAN,
  INGEST_EMBED_SPAN,
  INGEST_UPSERT_SPAN,
  INGEST_DELETE_SPAN,
]);

export const ctxflowAdapter: Adapter = {
  name: NAME,
  version: VERSION,
  dialect: "ctxflow",
  /** The wire carries no ctxflow version today (null); a declared one must share the major. */
  supports: (conventionVersion) =>
    conventionVersion === null ||
    conventionVersion.split(".")[0] === SEMCONV_VERSION.split(".")[0],
  normalize(input) {
    const { seq, span, spanAttributes: a, resourceAttributes: r } = input;
    const prov: Provenance = {
      confidence: "declared",
      method: "attribute",
      adapter: NAME,
      adapterVersion: VERSION,
      evidenceSeqs: [seq],
    };
    const shape = shapeOf(input);
    const ctx: Ctx = {
      input,
      out: emptyEntities(),
      prov,
      nameProv: { ...prov, method: "span-name" },
      startedAt: nanoToDate(span.startTimeUnixNano),
      endedAt: nanoToDate(span.endTimeUnixNano),
      shape,
      // Agent: declared id (gateway token) or the service of an agent-side span (turn, client
      // tool call). The conversation's agent is derived from the turn (`store.ts`).
      agentKey: firstNonEmpty(
        a.string("ctxflow.agent.id"),
        shape.isTurn || shape.isClientName
          ? r.string("service.name")
          : undefined,
      ),
    };
    // A `ctxflow.usage` span (an SDK or collector before 0.2.2) says nothing the core reads: it is
    // accepted and left out, so it is no tool call, retrieval, identity or signal.
    if (shape.isUsage) return ctx.out;
    // Observer spans are root spans of the worker: no identity, turn or tool call.
    if (span.name === INDEX_CHANGE_SPAN || span.name === SOURCE_VERSION_SPAN) {
      addObserverEvent(ctx, span.name === INDEX_CHANGE_SPAN);
      return ctx.out;
    }
    // Ingestion spans: pipeline events, no identity, turn or tool call.
    if (INGEST_WRITE_SPANS.has(span.name)) {
      addIngestSpan(ctx);
      return ctx.out;
    }
    // Record writes: pipeline events, no identity, turn or tool call.
    if (span.name === DATA_WRITE_SPAN) {
      addRecordWrite(ctx);
      return ctx.out;
    }
    // A step of another kind: what else the span says is read as before.
    addOtherStep(ctx);
    const conversationKey = addIdentity(ctx);
    if (shape.isTurn) addTurn(ctx, conversationKey);
    if (shape.tool !== undefined) addTool(ctx, shape.tool);
    const docs = documentKeys(a);
    // A span with documents that is not a tool call is a retrieval; `dedup` joins it to the
    // tool call that encloses it, if any.
    if (
      shape.tool === undefined &&
      (docs.indexes.length > 0 ||
        itemIdentityOf(a) !== undefined ||
        declaresRecordRead(a))
    ) {
      const call = toolCallOf(ctx, {
        toolName: RETRIEVAL_SPAN,
        kind: "retrieval",
        side: sideOf(shape, span.kind),
        status: statusOfCode(span.status.code),
        prov,
      });
      // An INTERNAL span with no action keys says nothing about its side: `dedup` takes the side
      // of the tool call that encloses it.
      if (
        span.kind !== SPAN_KIND_SERVER &&
        span.kind !== SPAN_KIND_CLIENT &&
        !shape.hasAction &&
        !shape.isClientName
      ) {
        call.sideInferred = true;
      }
      ctx.out.toolCalls.push(call);
    }
    addItems(ctx, docs);
    ctx.out.contextItems.push(
      ...recordItems(a, span.traceId, span.spanId, prov),
    );
    return ctx.out;
  },
};
