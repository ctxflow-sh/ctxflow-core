/**
 * The one unpacker of the projection: a span in the `ctxflow.*` namespace (`toCanonical`) into the columns of
 * `span` and the rows of its child tables. Pure and per span: it never looks at another span, keeps no state and
 * does not depend on arrival order.
 *
 * It reads `ctxflow.*` attributes and the structure of the span (kind, status, service, ids). It never reads the
 * span name. Each family has one discriminator attribute: `ctxflow.agent.operation` (an agent invocation),
 * `ctxflow.llm.operation` (a model call), `ctxflow.tool.kind` (a tool call), `ctxflow.ingest.operation` and
 * `ctxflow.data.operation` (lineage), `ctxflow.step.name` (a step). Model, provider and token attributes are read
 * from any span that carries them: an agent span that reports its own usage fills the token columns.
 *
 * Application calls (`app_*`, the MCP server and pair id of a tool call) have no `ctxflow.call.*` attribute yet:
 * `app-call.ts` reads the OTel core keys as a second native input (see there).
 */
import type { span, spanChunk, spanDocument } from "../db/schema";
import { declaredRecords } from "./data-records";
import { boundKey } from "./keys";
import type { Attributes } from "./types";
import {
  boundName,
  nonEmpty,
  SHA256_HEX,
  statusOfCode,
  stringifyScalars,
  tokenCount,
} from "./values";
import { parseDeclaredOperation } from "../../shared/operation-access";
import { CONVERSATION_TITLE, pickC1, titleOf } from "../semconv";
import {
  AGENT_BACKEND,
  AGENT_ID,
  AGENT_NAME,
  AGENT_OPERATION,
  AgentOperation,
  CALL_PROTOCOL,
  CALL_STATUS,
  CONVERSATION_ID,
  CTXFLOW_TOOL_NAME,
  DATA_KIND,
  DATA_OPERATION,
  DATA_SOURCE,
  END_USER_ID,
  LLM_MODEL,
  LLM_OPERATION,
  LLM_PROVIDER,
  LLM_TOKENS_CACHE_READ,
  LLM_TOKENS_CACHE_WRITE,
  LLM_TOKENS_INPUT,
  LLM_TOKENS_OUTPUT,
  LLM_TOKENS_REASONING,
  LlmOperation,
  RETRIEVAL_ITEM_HASHES,
  RETRIEVAL_ITEM_IDS,
  RETRIEVAL_ITEM_METADATA,
  RETRIEVAL_ITEM_SCORES,
  RETRIEVAL_ITEM_VERIFIABLE,
  SOURCE_ID,
  SOURCE_VERSION,
  TOOL_CALL_ID,
  TOOL_KIND,
  TOOL_STATUS,
  ToolKind,
} from "../semconv/generated";
import type { Canonical } from "./canonical";
import { appColumns, mcpPairId, mcpToolServer } from "./app-call";
import { observedColumns } from "./unpack-observed";
import {
  unpackStep,
  type ArtifactPairRow,
  type ArtifactRefRow,
} from "./unpack-step";

/**
 * The columns the unpacker fills: every column of `span` but the identity of the row and what the span event
 * itself carries (names, times, status), which `projectEvents` writes. All are required (`null` when the span does
 * not say), so a rebuild overwrites a column that a span no longer fills.
 */
export type SpanColumns = Required<
  Omit<
    typeof span.$inferInsert,
    | "id"
    | "tenantId"
    | "projectId"
    | "environmentId"
    | "traceId"
    | "spanId"
    | "traceRef"
    | "conversationRef"
    | "spanRef"
    | "parentSpanId"
    | "name"
    | "kind"
    | "serviceName"
    | "scopeName"
    | "scopeVersion"
    | "startedAt"
    | "endedAt"
    | "receivedAt"
    | "durationMs"
    | "status"
    | "seq"
  >
>;

/** A row of `span_document`, before the span id is known. */
export type SpanDocumentRow = Pick<
  typeof spanDocument.$inferInsert,
  | "rank"
  | "itemRef"
  | "score"
  | "kind"
  | "contentHash"
  | "textHash"
  | "declared"
  | "verifiable"
  | "identified"
>;

/** A row of `span_chunk`, before the span id is known. */
export type SpanChunkRow = Pick<
  typeof spanChunk.$inferInsert,
  "position" | "chunkId" | "textHash"
>;

/** What the unpacker reads of a span besides its attributes: the structure the OTLP envelope gives. */
export interface SpanStructure {
  traceId: string;
  spanId: string;
  /** OTLP `SpanKind`: UNSPECIFIED 0, INTERNAL 1, SERVER 2, CLIENT 3. */
  kind: number;
  /** OTLP status code: UNSET 0, OK 1, ERROR 2. */
  statusCode: number;
  /** `service.name` of the resource. */
  serviceName: string | undefined;
}

export interface Unpacked {
  columns: SpanColumns;
  documents: SpanDocumentRow[];
  artifactRefs: ArtifactRefRow[];
  artifactPairs: ArtifactPairRow[];
  chunks: SpanChunkRow[];
}

const SPAN_KIND_SERVER = 2;
const SPAN_KIND_CLIENT = 3;
const orNull = <T>(value: T | undefined): T | null => value ?? null;

/** A bounded key (`boundKey`) of a non-empty text attribute. */
function keyOf(a: Attributes, key: string): string | null {
  const value = nonEmpty(a.string(key));
  return value === undefined ? null : boundKey(value);
}

const textOf = (a: Attributes, key: string): string | null =>
  orNull(nonEmpty(a.string(key)));

/** The value when it is one of the members of the enum object, else undefined. */
function memberOf<T extends string>(
  members: Readonly<Record<string, T>>,
  value: string | undefined,
): T | undefined {
  return Object.values(members).find((m) => m === value);
}

const count = (a: Attributes, key: string): number | null =>
  orNull(tokenCount(a.number(key)));

/** `ok` or `error` as `ctxflow.tool.status` declares it. */
function declaredStatus(value: string | undefined): "ok" | "error" | undefined {
  const v = value?.toLowerCase();
  return v === "ok" || v === "error" ? v : undefined;
}

/** Agent key: `ctxflow.agent.id`, else on an agent invocation the agent name, else the service (never `unknown_service*`). */
function agentKeyOf(
  a: Attributes,
  isInvocation: boolean,
  serviceName: string | undefined,
): string | null {
  const id = keyOf(a, AGENT_ID);
  if (id !== null || !isInvocation) return id;
  const service =
    serviceName?.startsWith("unknown_service") === true
      ? undefined
      : nonEmpty(serviceName);
  const key = nonEmpty(a.string(AGENT_NAME)) ?? service;
  return key === undefined ? null : boundKey(key);
}

/** The members of a list attribute: undefined when the key is absent or not a list. */
function listOf(a: Attributes, key: string): unknown[] | undefined {
  const value = a.json(key);
  return Array.isArray(value) ? value : undefined;
}

const textAt = (
  list: readonly unknown[] | undefined,
  i: number,
): string | undefined =>
  nonEmpty(typeof list?.[i] === "string" ? list[i] : undefined);

/** A number of a list member (a double, or an int that arrives as decimal text). */
function numberAt(
  list: readonly unknown[] | undefined,
  i: number,
): number | undefined {
  const v = list?.[i];
  const n = typeof v === "string" && /^-?\d+$/.test(v) ? Number(v) : v;
  return typeof n === "number" && Number.isFinite(n) ? n : undefined;
}

/** The C1 keys of one item's metadata (a JSON object as text). */
function declaredOf(metadata: string | undefined) {
  if (metadata === undefined) return undefined;
  try {
    return pickC1(stringifyScalars(JSON.parse(metadata) as unknown));
  } catch {
    return undefined;
  }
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

/**
 * The items a span returned (`ctxflow.retrieval.item_*`, one member per item in the same order, `""` where the item
 * had none) and the records it read (`ctxflow.data.*`, a `record` item per valid id). A record whose rank an item
 * already holds is left out: a rank is one row.
 */
function documentsOf(
  a: Attributes,
  spanId: string,
  isRecordWrite: boolean,
): SpanDocumentRow[] {
  const ids = listOf(a, RETRIEVAL_ITEM_IDS);
  const hashes = listOf(a, RETRIEVAL_ITEM_HASHES);
  const scores = listOf(a, RETRIEVAL_ITEM_SCORES);
  const metadata = listOf(a, RETRIEVAL_ITEM_METADATA);
  const verifiable = listOf(a, RETRIEVAL_ITEM_VERIFIABLE);
  const items: SpanDocumentRow[] = (ids ?? []).map((_, j) => {
    const id = textAt(ids, j);
    const textHash = textAt(hashes, j);
    const score = numberAt(scores, j);
    const declared = declaredOf(textAt(metadata, j));
    return {
      rank: j,
      itemRef: boundKey(itemRefOf(id, textHash, spanId, j)),
      score: orNull(score),
      kind: "chunk",
      contentHash:
        textHash !== undefined && SHA256_HEX.test(textHash) ? textHash : null,
      textHash: orNull(textHash),
      declared: orNull(declared),
      verifiable:
        (id !== undefined || textHash !== undefined) &&
        verifiable?.[j] !== false,
      identified: id !== undefined,
    };
  });
  const taken = new Set(items.map((i) => i.rank));
  // A write declares the records it changed, not the ones it read: no `record` item.
  const records = isRecordWrite ? null : declaredRecords(a);
  for (const { id, position, version } of records?.records ?? []) {
    if (taken.has(position)) continue;
    const ref = `${records?.source}/${id}`;
    items.push({
      rank: position,
      itemRef: boundKey(ref),
      score: null,
      kind: "record",
      contentHash: null,
      textHash: null,
      declared: {
        [SOURCE_ID]: ref,
        ...(version === undefined ? {} : { [SOURCE_VERSION]: version }),
        [DATA_SOURCE]: records?.source ?? "",
        ...(records?.kind === undefined ? {} : { [DATA_KIND]: records.kind }),
      },
      verifiable: true,
      identified: true,
    });
  }
  return items;
}

/** One chunk per declared id (`ctxflow.chunks.*`): a place with no id has no row and keeps its text hash position. */
function chunksOf(a: Attributes): SpanChunkRow[] {
  const ids = listOf(a, "ctxflow.chunks.ids") ?? [];
  const hashes = listOf(a, "ctxflow.chunks.text_hashes");
  return ids.flatMap((id, position): SpanChunkRow[] =>
    typeof id !== "string" || id === ""
      ? []
      : [
          {
            position,
            chunkId: boundKey(id),
            textHash: orNull(textAt(hashes, position)),
          },
        ],
  );
}

/** The `tool_*` columns: all null (but the kind) unless the span is a tool call. */
function toolColumns(
  a: Attributes,
  structure: SpanStructure,
  toolKind: string | undefined,
  callId: string | null,
  status: ReturnType<typeof statusOfCode>,
  dialectOf: (key: string) => string,
): Pick<
  SpanColumns,
  | "toolName"
  | "toolKind"
  | "toolSide"
  | "toolCallId"
  | "toolRemote"
  | "toolServer"
  | "toolDeclaredOp"
  | "toolStatus"
  | "toolConfidence"
  | "toolAdapter"
  | "toolSideInferred"
> {
  const isTool = toolKind !== undefined;
  let toolSide: "server" | "client" | null = null;
  if (isTool)
    toolSide = structure.kind === SPAN_KIND_SERVER ? "server" : "client";
  return {
    toolName: isTool ? orNull(boundNameOf(a, CTXFLOW_TOOL_NAME)) : null,
    toolKind: orNull(toolKind),
    toolSide,
    toolCallId: isTool ? callId : null,
    toolRemote: isTool ? isRemote(structure.kind, a) : null,
    toolServer: isTool ? orNull(mcpToolServer(a, structure)) : null,
    toolDeclaredOp: isTool
      ? orNull(parseDeclaredOperation(nonEmpty(a.string(DATA_OPERATION))))
      : null,
    toolStatus: isTool
      ? (declaredStatus(a.string(TOOL_STATUS)) ??
        declaredStatus(a.string(CALL_STATUS)) ??
        status)
      : null,
    toolConfidence: isTool ? "declared" : null,
    toolAdapter: isTool ? dialectOf(TOOL_KIND) : null,
    toolSideInferred: null,
  };
}

/**
 * Unpacks one canonical span. `canonical.sources` says which dialect gave each family discriminator, for the
 * `*_adapter` columns (`ctxflow` when the span carries the attribute itself).
 */
export function unpack(
  canonical: Canonical,
  structure: SpanStructure,
): Unpacked {
  const a = canonical.attributes;
  const dialectOf = (key: string): string =>
    canonical.sources.get(key) ?? "ctxflow";
  const status = statusOfCode(structure.statusCode);

  // Agent invocation.
  const isInvocation =
    memberOf(AgentOperation, nonEmpty(a.string(AGENT_OPERATION))) !== undefined;
  // Model call.
  const llmOperation = memberOf(
    LlmOperation,
    nonEmpty(a.string(LLM_OPERATION)),
  );
  // Tool call; a tool that declares the records it read is a retrieval.
  const declaredKind = memberOf(ToolKind, nonEmpty(a.string(TOOL_KIND)));
  const step = unpackStep(a, structure.statusCode);
  const toolKind =
    declaredKind === ToolKind.TOOL &&
    declaredRecords(a) !== null &&
    !step.isRecordWrite
      ? ToolKind.RETRIEVAL
      : declaredKind;
  const isTool = toolKind !== undefined;

  const callId = textOf(a, TOOL_CALL_ID);
  const app = appColumns(a, {
    kind: structure.kind,
    statusCode: structure.statusCode,
    serviceName: structure.serviceName,
    isModelCall: llmOperation !== undefined,
  });

  const columns: SpanColumns = {
    conversationKey: keyOf(a, CONVERSATION_ID),
    conversationTitle: orNull(titleOf(a.string(CONVERSATION_TITLE))),
    endUserRef: keyOf(a, END_USER_ID),
    agentKey: agentKeyOf(a, isInvocation, structure.serviceName),
    agentName: orNull(boundNameOf(a, AGENT_NAME)),
    runtime: textOf(a, AGENT_BACKEND),
    turnKind: isInvocation ? "agent" : null,
    turnStatus: isInvocation ? status : null,
    turnConfidence: isInvocation ? "declared" : null,
    turnAdapter: isInvocation ? dialectOf(AGENT_OPERATION) : null,
    llmOperation: orNull(llmOperation),
    llmConfidence: llmOperation === undefined ? null : "declared",
    // Existed for the dedup of the old normalizer; nothing reads it.
    transportDialect: null,
    llmProvider: textOf(a, LLM_PROVIDER),
    llmModel: textOf(a, LLM_MODEL),
    llmTokensIn: count(a, LLM_TOKENS_INPUT),
    llmTokensOut: count(a, LLM_TOKENS_OUTPUT),
    llmTokensCacheRead: count(a, LLM_TOKENS_CACHE_READ),
    llmTokensCacheWrite: count(a, LLM_TOKENS_CACHE_WRITE),
    llmTokensReasoning: count(a, LLM_TOKENS_REASONING),
    ...toolColumns(a, structure, toolKind, callId, status, dialectOf),
    pairId: isTool ? (callId ?? mcpPairId(a) ?? app.pairId) : app.pairId,
    ...app.columns,
    ...step.columns,
    ...observedColumns(a, step.record, step.isRecordWrite),
  };

  return {
    columns,
    documents: documentsOf(a, structure.spanId, step.isRecordWrite),
    artifactRefs: step.artifactRefs,
    artifactPairs: step.artifactPairs,
    chunks: chunksOf(a),
  };
}

/**
 * A call that crosses a process boundary, so its other side is expected as a span of another service: span kind
 * CLIENT, or an MCP call (`ctxflow.call.protocol` `mcp`). An INTERNAL in-process tool or retriever is not remote.
 */
function isRemote(kind: number, a: Attributes): boolean {
  return (
    kind === SPAN_KIND_CLIENT || nonEmpty(a.string(CALL_PROTOCOL)) === "mcp"
  );
}

/** A name attribute, bounded like a mark; null when it is absent or empty. */
function boundNameOf(a: Attributes, key: string): string | undefined {
  const name = nonEmpty(a.string(key));
  return name === undefined ? undefined : boundName(name);
}
