import {
  emptyEntities,
  type Adapter,
  type AdapterInput,
  type Entities,
  type Provenance,
  type SignalDraft,
} from "../types";

/**
 * OTel GenAI adapter (M06 T5). Reads the `gen_ai.*` attributes of the OpenTelemetry GenAI
 * semantic conventions (registry pinned in ctxflow-edge `dialects/otel-genai.yaml`, v0.1.0 of
 * semantic-conventions-genai). Content keys (`gen_ai.input.messages`, `gen_ai.tool.call.*`,
 * `gen_ai.retrieval.documents`...) never reach the core (custody), so the adapter cannot read them.
 *
 * | `gen_ai.operation.name`                 | Output                                        | Signal |
 * | --------------------------------------- | --------------------------------------------- | ------ |
 * | `invoke_agent`                          | turn (+ agent, conversation, principal)       | S1     |
 * | `execute_tool`                          | tool call (name, call id as `pairId`)         | S3     |
 * | `retrieval`                             | tool call (no items: documents are content)   | S3     |
 * | any `gen_ai.*` span with a conversation | conversation (+ principal)                    | S2     |
 *
 * Confidence is `declared` (the emitter said it, nobody observed it), method `attribute`.
 * Token usage of `chat` spans is not mapped here: it belongs to the turn above the span and needs
 * the trace-level `dedup` stage (T6). A `usage` on the `invoke_agent` span itself is mapped.
 */

const ADAPTER = "otel-genai";
const VERSION = "1";

const OP = "gen_ai.operation.name";
/** Custody hash of the retrieved documents, made at the edge (S6). */
const CUSTODY_DOCUMENTS = "ctxflow.custody.hmac.gen_ai.retrieval.documents";

const nanoToDate = (nano: string): Date =>
  new Date(Number(BigInt(nano) / 1_000_000n));

/** Name of the tool of an `execute_tool` span: the attribute, else the span name suffix. */
function toolName(input: AdapterInput): string {
  const named = input.spanAttributes.string("gen_ai.tool.name");
  if (named !== undefined && named !== "") return named;
  const suffix = /^execute_tool\s+(.+)$/.exec(input.span.name)?.[1];
  return suffix ?? "unknown";
}

function spanStatus(input: AdapterInput): "ok" | "error" | "unset" {
  if (input.span.status.code === 2 || input.spanAttributes.has("error.type")) {
    return "error";
  }
  return input.span.status.code === 1 ? "ok" : "unset";
}

export const otelGenAiAdapter: Adapter = {
  name: ADAPTER,
  version: VERSION,
  dialect: "otel-genai",
  // The attribute names used here are stable across the schema URLs seen in the wild (1.3x.x and
  // semantic-conventions-genai 0.1.0), so every version (or none) is accepted.
  supports: () => true,
  normalize(input) {
    const { seq, span, spanAttributes: attrs, resourceAttributes } = input;
    const out: Entities = emptyEntities();
    const op = attrs.string(OP);
    const prov: Provenance = {
      confidence: "declared",
      method: "attribute",
      adapter: ADAPTER,
      adapterVersion: VERSION,
      evidenceSeqs: [seq],
    };
    const startedAt = nanoToDate(span.startTimeUnixNano);
    const endedAt = nanoToDate(span.endTimeUnixNano);
    const signal = (kind: SignalDraft["signal"]): void => {
      out.signals.push({ signal: kind, seenAt: startedAt, prov });
    };

    const conversationKey = attrs.string("gen_ai.conversation.id");
    const userRef = attrs.string("user.id") ?? attrs.string("enduser.id");
    const agentName =
      attrs.string("gen_ai.agent.name") ?? attrs.string("gen_ai.agent.id");
    // Agent key: its declared name or id, else the service that emitted the span.
    const agentKey =
      agentName ?? resourceAttributes.string("service.name") ?? undefined;
    const isAgentSpan = op === "invoke_agent";

    if (isAgentSpan && agentKey !== undefined) {
      const name = attrs.string("gen_ai.agent.name");
      out.agents.push({
        serviceName: agentKey,
        ...(name === undefined ? {} : { name }),
        prov,
      });
    }
    if (userRef !== undefined) {
      out.principals.push({ userRef, kind: "human", prov });
    }
    if (conversationKey !== undefined) {
      out.conversations.push({
        conversationKey,
        // Only the agent span names the agent; a chat or tool span would invent a second one.
        ...(isAgentSpan && agentKey !== undefined
          ? { serviceName: agentKey }
          : {}),
        ...(userRef === undefined ? {} : { userRef }),
        firstSeen: startedAt,
        lastSeen: endedAt,
        prov,
      });
    }
    if (conversationKey !== undefined || userRef !== undefined) signal("S2");

    if (isAgentSpan) {
      const tokensIn = attrs.number("gen_ai.usage.input_tokens");
      const tokensOut = attrs.number("gen_ai.usage.output_tokens");
      out.turns.push({
        traceId: span.traceId,
        rootSpanId: span.spanId,
        parentSpanId: span.parentSpanId,
        ...(agentKey === undefined ? {} : { serviceName: agentKey }),
        ...(conversationKey === undefined ? {} : { conversationKey }),
        startedAt,
        endedAt,
        ...(tokensIn === undefined ? {} : { tokensIn }),
        ...(tokensOut === undefined ? {} : { tokensOut }),
        status: spanStatus(input),
        prov,
      });
      signal("S1");
    } else if (op === "execute_tool" || op === "retrieval") {
      const callId = attrs.string("gen_ai.tool.call.id");
      out.toolCalls.push({
        traceId: span.traceId,
        spanRef: span.spanId,
        parentSpanId: span.parentSpanId,
        toolName: op === "retrieval" ? "retrieval" : toolName(input),
        side: "client",
        status: spanStatus(input),
        ...(callId === undefined ? {} : { pairId: callId }),
        prov,
      });
      signal("S3");
      if (op === "retrieval" && attrs.has(CUSTODY_DOCUMENTS)) signal("S6");
    }
    return out;
  },
};
