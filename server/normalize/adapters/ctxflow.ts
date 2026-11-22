import { SEMCONV_VERSION, pickC1 } from "../../semconv";
import {
  AGENT_TOOL_CALL_SPAN,
  AGENT_TURN_SPAN,
  CUSTODY_HMAC_PREFIX,
  RETRIEVAL_SPAN,
  USAGE_SPAN_NAME,
} from "../../semconv/generated";
import { MCP_TOOL_SPAN_PREFIX } from "../registry";
import {
  emptyEntities,
  type Adapter,
  type AdapterInput,
  type ContextItemDraft,
  type Entities,
  type Provenance,
  type SignalKind,
  type ToolCallDraft,
} from "../types";
import {
  nanoToDate,
  statusOfCode,
  SHA256_HEX,
  docIndex,
  firstNonEmpty,
  nonEmpty,
  stringifyScalars,
  tokenCount,
} from "../values";

/**
 * `ctxflow.*` adapter (M06 T3): what `ctxflow-otel` emits and the spike's spans (prefix
 * translated to `ctxflow.`). Names and keys come from the edge semconv registry (`spans.yaml`,
 * `c1`-`c5`, `custody.yaml`). Everything it reads is declared by the emitter, so its
 * confidence is `declared` (§4.3); signals are `observed` (we saw the span).
 *
 * Span -> entity: `agent.turn` turn; `agent.tool_call` client tool call; `mcp.tool {name}` and
 * `tool.{name}` tool calls; a span with `retrieval.documents.{i}.*` that is not a tool call is a
 * `retrieval` tool call (`dedup` joins it to the tool call that encloses it); those keys give
 * the context items of the span's own tool call; `ctxflow.usage` S7.
 * Pure: one span in, drafts out. Empty strings count as absent for every key.
 */
const NAME = "ctxflow";
const VERSION = "3";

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
    if (!key.startsWith(CUSTODY_HMAC_PREFIX)) continue;
    const content = DOC_CONTENT_KEY.exec(
      key.slice(CUSTODY_HMAC_PREFIX.length),
    )?.[1];
    const i = content === undefined ? undefined : docIndex(content);
    const hash = i === undefined ? undefined : a.string(key);
    if (i !== undefined && hash !== undefined && SHA256_HEX.test(hash)) {
      hashes.set(i, hash);
    }
  }
  return { indexes: [...indexes].sort((x, y) => x - y), hashes };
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
  const tool = declaredTool ?? named;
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
  signals: Set<SignalKind>;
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
    out.conversations.push({
      conversationKey,
      ...(userId === undefined ? {} : { userRef: userId }),
      firstSeen: startedAt,
      lastSeen: endedAt,
      prov,
    });
  }
  if (conversationKey !== undefined || userId !== undefined) {
    ctx.signals.add("S2");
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
  ctx.signals.add("S1");
}

/** A tool call (or, with `kind` retrieval, a retrieval) written by this span. */
function toolCallOf(
  ctx: Ctx,
  fields: Pick<ToolCallDraft, "toolName" | "kind" | "side" | "status" | "prov">,
): ToolCallDraft {
  const { span } = ctx.input;
  return {
    traceId: span.traceId,
    spanRef: span.spanId,
    parentSpanId: span.parentSpanId,
    startedAt: ctx.startedAt,
    endedAt: ctx.endedAt,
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
      kind: "tool",
      side,
      status: declared ?? statusOfCode(span.status.code),
      prov: ctx.shape.toolDeclared ? ctx.prov : ctx.nameProv,
    }),
  );
  ctx.signals.add("S3");
}

/** Context items of the documents of the span, on the span's own tool call. */
function addItems(ctx: Ctx, docs: DocumentKeys): void {
  const { span, spanAttributes: a } = ctx.input;
  const items: ContextItemDraft[] = [];
  let withMetadata = false;
  for (const i of docs.indexes) {
    const base = `retrieval.documents.${i}.document`;
    const itemRef = nonEmpty(a.string(`${base}.id`));
    if (itemRef === undefined) continue;
    const score = a.number(`${base}.score`);
    const metadata = metadataObject(a.json(`${base}.metadata`));
    if (metadata !== undefined && Object.keys(metadata).length > 0) {
      withMetadata = true;
    }
    const c1 = pickC1(metadata);
    const contentHash = docs.hashes.get(i);
    items.push({
      traceId: span.traceId,
      toolSpanRef: span.spanId,
      rank: i,
      kind: "chunk",
      itemRef,
      ...(score === undefined ? {} : { score }),
      ...(c1 === undefined ? {} : { declaredC1: c1 }),
      ...(contentHash === undefined ? {} : { contentHash }),
      prov: ctx.prov,
    });
  }
  ctx.out.contextItems.push(...items);
  if (items.some((i) => i.score !== undefined)) ctx.signals.add("S4");
  if (withMetadata) ctx.signals.add("S5");
  if (items.some((i) => i.contentHash !== undefined)) ctx.signals.add("S6");
}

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
      signals: new Set<SignalKind>(),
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
    const conversationKey = addIdentity(ctx);
    if (shape.isTurn) addTurn(ctx, conversationKey);
    if (shape.tool !== undefined) addTool(ctx, shape.tool);
    const docs = documentKeys(a);
    // A span with documents that is not a tool call is a retrieval; `dedup` joins it to the
    // tool call that encloses it, if any.
    if (shape.tool === undefined && docs.indexes.length > 0) {
      ctx.out.toolCalls.push(
        toolCallOf(ctx, {
          toolName: RETRIEVAL_SPAN,
          kind: "retrieval",
          side: sideOf(shape, span.kind),
          status: statusOfCode(span.status.code),
          prov,
        }),
      );
    }
    addItems(ctx, docs);
    if (shape.isUsage) ctx.signals.add("S7");
    const observed: Provenance = {
      ...prov,
      confidence: "observed",
      method: "span",
    };
    for (const signal of ctx.signals) {
      ctx.out.signals.push({ signal, seenAt: ctx.startedAt, prov: observed });
    }
    return ctx.out;
  },
};
