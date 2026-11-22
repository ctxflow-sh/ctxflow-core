import {
  emptyEntities,
  type Adapter,
  type AdapterInput,
  type Entities,
  type Provenance,
  type SignalDraft,
} from "../types";
import { firstNonEmpty, nonEmpty, tokenCount } from "../values";
import {
  GEN_AI_AGENT_ID,
  GEN_AI_CONVERSATION_ID,
  GEN_AI_OPERATION,
  OPERATION_EXECUTE_TOOL,
  SESSION_ID,
  USER_ID,
} from "../../semconv/generated";

/**
 * OTel GenAI adapter (M06 T5). Reads the `gen_ai.*` attributes of the OpenTelemetry GenAI
 * semantic conventions (registry pinned in ctxflow-edge `dialects/otel-genai.yaml`, v0.1.0 of
 * semantic-conventions-genai). Content keys (`gen_ai.input.messages`, `gen_ai.tool.call.arguments`,
 * `gen_ai.tool.call.result`, `gen_ai.retrieval.documents`...) never reach the core (custody), so
 * the adapter cannot read them; ids such as `gen_ai.tool.call.id` do arrive. Empty strings count
 * as absent for every key.
 *
 * | Input                                              | Output                                   | Signal |
 * | -------------------------------------------------- | ---------------------------------------- | ------ |
 * | `gen_ai.operation.name` = `invoke_*` (agent, workflow, runner...) | turn candidate (+ agent)  | S1     |
 * | `execute_tool`, `retrieval`                        | tool call                                | S3     |
 * | `gen_ai.conversation.id`, else `session.id`        | conversation (+ principal)               | S2     |
 * | `user.id`, else `enduser.id`                       | principal                                | S2     |
 * | custody hash of `gen_ai.retrieval.documents`       | none                                     | S6     |
 *
 * Rules:
 * - Every `invoke_*` span is a turn candidate; `dedup` keeps the outermost (root) one per trace.
 * - Agent key: `gen_ai.agent.id` (stable), else `gen_ai.agent.name`, else `service.name` (never
 *   `unknown_service:*`).
 * - The conversation carries no agent: a span cannot tell whether it is the outermost agent
 *   (multi-agent traces would let the last sub-agent win). T6 derives it from the chosen root turn.
 * - Tool call `side`: span kind SERVER (2) is `server`, else `client`. `pairId` is
 *   `gen_ai.tool.call.id`, else for MCP `jsonrpc.request.id` (prefixed by `mcp.session.id`).
 * - Tokens: `gen_ai.usage.input_tokens` / `output_tokens` (deprecated `prompt_tokens` /
 *   `completion_tokens` as fallback), only safe non-negative integers. Only the `invoke_*` span's own
 *   usage is mapped; summing `chat` children belongs to T6.
 *
 * Confidence is `declared` (the emitter said it, nobody observed it), method `attribute`.
 */

const ADAPTER = "otel-genai";
const VERSION = "2";

/** Custody hash of the retrieved documents, made at the edge (S6). */
const CUSTODY_DOCUMENTS = "ctxflow.custody.hmac.gen_ai.retrieval.documents";

const nanoToDate = (nano: string): Date =>
  new Date(Number(BigInt(nano) / 1_000_000n));

/** Non-empty string attribute (empty counts as absent). */
function str(input: AdapterInput, key: string): string | undefined {
  return nonEmpty(input.spanAttributes.string(key));
}

/** First of the keys that holds a safe non-negative integer. */
function count(input: AdapterInput, ...keys: string[]): number | undefined {
  for (const key of keys) {
    const n = tokenCount(input.spanAttributes.number(key));
    if (n !== undefined) return n;
  }
  return undefined;
}

/** Name of the tool of an `execute_tool` span: the attribute, else the span name suffix. */
function toolName(input: AdapterInput): string {
  const named = str(input, "gen_ai.tool.name");
  if (named !== undefined) return named;
  return /^execute_tool\s+(.+)$/.exec(input.span.name)?.[1] ?? "unknown";
}

/** Id that pairs the tool call with its twin: the model's call id, else the MCP JSON-RPC id. */
function pairId(input: AdapterInput): string | undefined {
  const callId = str(input, "gen_ai.tool.call.id");
  if (callId !== undefined) return callId;
  const rpc =
    str(input, "jsonrpc.request.id") ??
    count(input, "jsonrpc.request.id")?.toString();
  if (rpc === undefined) return undefined;
  const session = str(input, "mcp.session.id");
  return session === undefined ? rpc : `${session}:${rpc}`;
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
    const op = str(input, GEN_AI_OPERATION);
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

    const conversationKey = firstNonEmpty(
      attrs.string(GEN_AI_CONVERSATION_ID),
      attrs.string(SESSION_ID),
    );
    const userRef = firstNonEmpty(
      attrs.string(USER_ID),
      attrs.string("enduser.id"),
    );
    const service = nonEmpty(resourceAttributes.string("service.name"));
    const agentKey = firstNonEmpty(
      attrs.string(GEN_AI_AGENT_ID),
      attrs.string("gen_ai.agent.name"),
      service?.startsWith("unknown_service") === true ? undefined : service,
    );
    const isTurn = op !== undefined && op.startsWith("invoke_");

    if (isTurn && agentKey !== undefined) {
      const name = str(input, "gen_ai.agent.name");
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
        ...(userRef === undefined ? {} : { userRef }),
        firstSeen: startedAt,
        lastSeen: endedAt,
        prov,
      });
    }
    if (conversationKey !== undefined || userRef !== undefined) signal("S2");

    if (isTurn) {
      const tokensIn = count(
        input,
        "gen_ai.usage.input_tokens",
        "gen_ai.usage.prompt_tokens",
      );
      const tokensOut = count(
        input,
        "gen_ai.usage.output_tokens",
        "gen_ai.usage.completion_tokens",
      );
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
    } else if (op === OPERATION_EXECUTE_TOOL || op === "retrieval") {
      const pair = pairId(input);
      out.toolCalls.push({
        traceId: span.traceId,
        spanRef: span.spanId,
        parentSpanId: span.parentSpanId,
        toolName: op === "retrieval" ? "retrieval" : toolName(input),
        side: span.kind === 2 ? "server" : "client",
        status: spanStatus(input),
        ...(pair === undefined ? {} : { pairId: pair }),
        prov,
      });
      signal("S3");
      if (op === "retrieval" && attrs.has(CUSTODY_DOCUMENTS)) signal("S6");
    }
    return out;
  },
};
