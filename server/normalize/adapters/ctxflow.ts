import { SEMCONV_VERSION, pickC1 } from "../../semconv";
import {
  AGENT_TOOL_CALL_SPAN,
  AGENT_TURN_SPAN,
  CUSTODY_HMAC_PREFIX,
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
} from "../types";
import {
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
 * `tool.{name}` tool calls; `retrieval.documents.{i}.*` context items; `ctxflow.usage` S7.
 * Pure: one span in, drafts out. Empty strings count as absent for every key.
 */
const NAME = "ctxflow";
const VERSION = "2";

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

const nanoToDate = (nano: string): Date =>
  new Date(Number(BigInt(nano) / 1_000_000n));

/** `unset`/`ok`/`error` from an OTel status code. */
function spanStatus(code: number): "ok" | "error" | "unset" {
  return code === 1 ? "ok" : code === 2 ? "error" : "unset";
}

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
    const out: Entities = emptyEntities();
    const prov: Provenance = {
      confidence: "declared",
      method: "attribute",
      adapter: NAME,
      adapterVersion: VERSION,
      evidenceSeqs: [seq],
    };
    const nameProv: Provenance = { ...prov, method: "span-name" };
    const observed: Provenance = {
      ...prov,
      confidence: "observed",
      method: "span",
    };
    const startedAt = nanoToDate(span.startTimeUnixNano);
    const endedAt = nanoToDate(span.endTimeUnixNano);
    const signals = new Set<SignalKind>();
    const keys = [...a.keys()];

    const isTurn = span.name === AGENT_TURN_SPAN;
    const isClientName = span.name === AGENT_TOOL_CALL_SPAN;
    const isMcpTool = span.name.startsWith(MCP_TOOL_SPAN_PREFIX);
    const isDotTool = span.name.startsWith(TOOL_SPAN_PREFIX);
    const hasAction = keys.some((k) => k.startsWith(ACTION_PREFIX));
    const isUsage =
      span.name === USAGE_SPAN_NAME ||
      keys.some((k) => k.startsWith(USAGE_PREFIX));

    // Tool name: declared attribute first, else the suffix of the span name.
    const declaredTool = firstNonEmpty(
      a.string("tool.name"),
      a.string("gen_ai.tool.name"),
    );
    const prefix = isMcpTool
      ? MCP_TOOL_SPAN_PREFIX
      : isDotTool
        ? TOOL_SPAN_PREFIX
        : undefined;
    const tool =
      declaredTool ??
      (prefix === undefined
        ? undefined
        : nonEmpty(span.name.slice(prefix.length)));
    const isToolCall =
      tool !== undefined &&
      (isClientName || isMcpTool || isDotTool || hasAction);

    // Agent: declared id (gateway token) or the service of an agent-side span (turn, client
    // tool call). The conversation's agent is derived from the root turn in T6.
    const agentKey = firstNonEmpty(
      a.string("ctxflow.agent.id"),
      isTurn || isClientName ? r.string("service.name") : undefined,
    );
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
        ...(agentKey === undefined ? {} : { serviceName: agentKey }),
        ...(userId === undefined ? {} : { userRef: userId }),
        firstSeen: startedAt,
        lastSeen: endedAt,
        prov,
      });
    }
    if (conversationKey !== undefined || userId !== undefined) {
      signals.add("S2");
    }

    if (isTurn) {
      const tokensIn = tokenCount(a.number("gen_ai.usage.input_tokens"));
      const tokensOut = tokenCount(a.number("gen_ai.usage.output_tokens"));
      out.turns.push({
        traceId: span.traceId,
        rootSpanId: span.spanId,
        parentSpanId: span.parentSpanId,
        ...(conversationKey === undefined ? {} : { conversationKey }),
        ...(agentKey === undefined ? {} : { serviceName: agentKey }),
        startedAt,
        endedAt,
        ...(tokensIn === undefined ? {} : { tokensIn }),
        ...(tokensOut === undefined ? {} : { tokensOut }),
        status: spanStatus(span.status.code),
        prov: nameProv,
      });
      signals.add("S1");
    }

    if (isToolCall) {
      // `agent.tool_call` and `mcp.tool` say their side; a `tool.{name}` span or an action span
      // takes it from its kind, and an INTERNAL one is server only with `ctxflow.action.*`.
      const side: "client" | "server" = isClientName
        ? "client"
        : isMcpTool
          ? "server"
          : span.kind === SPAN_KIND_SERVER
            ? "server"
            : span.kind === SPAN_KIND_CLIENT
              ? "client"
              : hasAction
                ? "server"
                : "client";
      const status =
        declaredStatus(
          a.string(
            side === "client" ? "ctxflow.tool.status" : "ctxflow.action.status",
          ),
        ) ?? spanStatus(span.status.code);
      // No `pair_id`: client and server spans of one call are paired by T6 (server parent =
      // client span, or siblings of the turn), which sees the whole trace.
      out.toolCalls.push({
        traceId: span.traceId,
        spanRef: span.spanId,
        parentSpanId: span.parentSpanId,
        toolName: tool,
        side,
        status,
        prov: declaredTool === undefined ? nameProv : prov,
      });
      signals.add("S3");
    }

    // Items belong to this span when it is a tool call, else to its parent.
    const toolSpanRef = isToolCall ? span.spanId : span.parentSpanId;
    const docs = documentKeys(a);
    const items: ContextItemDraft[] = [];
    let withMetadata = false;
    if (toolSpanRef !== "") {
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
          toolSpanRef,
          rank: i,
          kind: "chunk",
          itemRef,
          ...(score === undefined ? {} : { score }),
          ...(c1 === undefined ? {} : { declaredC1: c1 }),
          ...(contentHash === undefined ? {} : { contentHash }),
          prov,
        });
      }
    }
    out.contextItems.push(...items);
    if (items.some((i) => i.score !== undefined)) signals.add("S4");
    if (withMetadata) signals.add("S5");
    if (items.some((i) => i.contentHash !== undefined)) signals.add("S6");
    if (isUsage) signals.add("S7");

    for (const signal of signals) {
      out.signals.push({ signal, seenAt: startedAt, prov: observed });
    }
    return out;
  },
};
