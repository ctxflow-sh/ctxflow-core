import { SEMCONV_VERSION, pickC1, type DeclaredC1 } from "../../semconv";
import {
  emptyEntities,
  type Adapter,
  type AdapterInput,
  type ContextItemDraft,
  type Entities,
  type Provenance,
  type SignalKind,
} from "../types";

/**
 * `ctxflow.*` adapter (M06 T3): what `ctxflow-otel` emits and the spike's spans (prefix
 * translated to `ctxflow.`). Names and keys come from the edge semconv registry (`spans.yaml`,
 * `c1`-`c5`, `custody.yaml`). Everything it reads is declared by the emitter, so its
 * confidence is `declared` (§4.3); signals are `observed` (we saw the span).
 *
 * Span -> entity: `agent.turn` turn; `agent.tool_call` client tool call; `mcp.tool {name}` and
 * `tool.{name}` server tool calls; `retrieval.documents.{i}.*` context items of the tool call
 * that is the parent of the span; `ctxflow.usage` S7. Pure: one span in, drafts out.
 */
const NAME = "ctxflow";
const VERSION = "1";

/** OTLP `SpanKind.SPAN_KIND_SERVER`. */
const SPAN_KIND_SERVER = 2;
const TURN_SPAN = "agent.turn";
const CLIENT_TOOL_SPAN = "agent.tool_call";
const SERVER_TOOL_PREFIXES = ["mcp.tool ", "tool."];
const USAGE_SPAN = "ctxflow.usage";
const CUSTODY_HMAC_PREFIX = "ctxflow.custody.hmac.";

const DOC_KEY = /^retrieval\.documents\.(\d+)\.document\.(id|score|metadata)$/;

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

/** The C1 keys of a document's metadata: a JSON string (OpenInference) or a nested map. */
function metadataC1(value: unknown): DeclaredC1 | undefined {
  if (typeof value === "string") {
    try {
      return pickC1(JSON.parse(value));
    } catch {
      return undefined;
    }
  }
  return pickC1(value);
}

function toolName(
  name: string,
  attrs: AdapterInput["spanAttributes"],
): string | undefined {
  const declared =
    attrs.string("tool.name") ?? attrs.string("gen_ai.tool.name");
  if (declared !== undefined) return declared;
  for (const prefix of SERVER_TOOL_PREFIXES) {
    if (name.startsWith(prefix) && name.length > prefix.length) {
      return name.slice(prefix.length);
    }
  }
  return undefined;
}

function contextItems(
  input: AdapterInput,
  prov: Provenance,
): ContextItemDraft[] {
  const { span, spanAttributes: a } = input;
  if (span.parentSpanId === "") return [];
  const indexes = new Set<number>();
  for (const key of a.keys()) {
    const found = DOC_KEY.exec(key);
    if (found?.[1] !== undefined) indexes.add(Number(found[1]));
  }
  const out: ContextItemDraft[] = [];
  for (const i of [...indexes].sort((x, y) => x - y)) {
    const prefix = `retrieval.documents.${i}.document`;
    const id = a.string(`${prefix}.id`);
    if (id === undefined) continue;
    const score = a.number(`${prefix}.score`);
    const c1 = metadataC1(a.json(`${prefix}.metadata`));
    const hash = a.string(`${CUSTODY_HMAC_PREFIX}${prefix}.content`);
    out.push({
      traceId: span.traceId,
      toolSpanRef: span.parentSpanId,
      rank: i,
      kind: "chunk",
      itemRef: id,
      ...(score === undefined ? {} : { score }),
      ...(c1 === undefined ? {} : { declaredC1: c1 }),
      ...(hash === undefined ? {} : { contentHash: hash }),
      prov,
    });
  }
  return out;
}

export const ctxflowAdapter: Adapter = {
  name: NAME,
  version: VERSION,
  dialect: "ctxflow",
  /** The wire carries no convention version today (null); a declared one must share the major. */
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

    const isTurn = span.name === TURN_SPAN;
    const isClientTool = span.name === CLIENT_TOOL_SPAN;
    const tool = toolName(span.name, a);
    const isServerTool =
      !isClientTool &&
      (SERVER_TOOL_PREFIXES.some((p) => span.name.startsWith(p)) ||
        a.has("ctxflow.action.status"));
    const isUsage = span.name === USAGE_SPAN || a.has("ctxflow.usage.method");

    // Agent: declared id (gateway token) or the service of an agent-side span. An MCP server
    // span without a declared id is not the agent.
    const agentId = a.string("ctxflow.agent.id");
    const agentSide = isTurn || isClientTool || isUsage;
    const agentKey =
      agentId ?? (agentSide ? r.string("service.name") : undefined);
    if (agentKey !== undefined) {
      const runtime = a.string("ctxflow.agent.backend");
      out.agents.push({
        serviceName: agentKey,
        ...(runtime === undefined ? {} : { runtime }),
        prov,
      });
    }

    const userId = a.string("user.id");
    if (userId !== undefined) out.principals.push({ userRef: userId, prov });
    const conversationKey =
      a.string("gen_ai.conversation.id") ?? a.string("session.id");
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
      const tokensIn = a.number("gen_ai.usage.input_tokens");
      const tokensOut = a.number("gen_ai.usage.output_tokens");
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

    if ((isClientTool || isServerTool) && tool !== undefined) {
      const side = isClientTool ? "client" : "server";
      const status =
        declaredStatus(
          a.string(
            isClientTool ? "ctxflow.tool.status" : "ctxflow.action.status",
          ),
        ) ?? spanStatus(span.status.code);
      // Client and server rows of one call meet when the server span is a child of the client
      // span (OTel: a SERVER span's parent is the remote CLIENT span): the client's pair id is
      // its own span id, the server's is its parent's. Sibling spans (context propagated at
      // turn level) are not paired here: a trace-level stage (T6) has to do it.
      const pairId = isClientTool
        ? span.spanId
        : span.kind === SPAN_KIND_SERVER
          ? span.parentSpanId
          : "";
      out.toolCalls.push({
        traceId: span.traceId,
        spanRef: span.spanId,
        parentSpanId: span.parentSpanId,
        toolName: tool,
        side,
        status,
        ...(pairId === "" ? {} : { pairId }),
        prov: nameProv,
      });
      signals.add("S3");
    }

    const items = contextItems(input, prov);
    out.contextItems.push(...items);
    if (items.some((i) => i.score !== undefined)) signals.add("S4");
    if (
      [...a.keys()].some((k) =>
        /^retrieval\.documents\.\d+\.document\.metadata$/.test(k),
      )
    ) {
      signals.add("S5");
    }
    if (items.some((i) => i.contentHash !== undefined)) signals.add("S6");
    if (isUsage) signals.add("S7");

    for (const signal of signals) {
      out.signals.push({ signal, seenAt: startedAt, prov: observed });
    }
    return out;
  },
};
