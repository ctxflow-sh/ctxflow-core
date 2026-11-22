import {
  emptyEntities,
  type Adapter,
  type AdapterInput,
  type Entities,
  type Provenance,
  type SignalDraft,
  type ToolKind,
} from "../types";
import { nanoToDate, firstNonEmpty, nonEmpty, tokenCount } from "../values";
import {
  GEN_AI_AGENT_ID,
  GEN_AI_CONVERSATION_ID,
  GEN_AI_OPERATION,
  OPERATION_EXECUTE_TOOL,
  RETRIEVAL_SPAN,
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
 * | `execute_tool`, `retrieval`                        | tool call (kind tool / retrieval)        | S3     |
 * | `chat`, `text_completion`, `generate_content`      | LLM call (model, usage)                  |        |
 * | `gen_ai.conversation.id`, else `session.id`        | conversation (+ principal)               | S2     |
 * | `user.id`, else `enduser.id`                       | principal                                | S2     |
 * | custody hash of `gen_ai.retrieval.documents`       | none                                     | S6     |
 *
 * Rules:
 * - Every `invoke_*` span is a turn candidate; `dedup` keeps the outermost (root) one per trace.
 * - Agent key: `gen_ai.agent.id` (stable), else `gen_ai.agent.name`, else `service.name` (never
 *   `unknown_service:*`).
 * - The conversation carries no agent: a span cannot tell whether it is the outermost agent
 *   (multi-agent traces would let the last sub-agent win). The store derives it from the turn.
 * - Tool call `side`: span kind SERVER (2) is `server`, else `client`. `pairId` is
 *   `gen_ai.tool.call.id`, else for MCP `jsonrpc.request.id` (prefixed by `mcp.session.id`).
 * - Tokens: `gen_ai.usage.input_tokens` / `output_tokens` (deprecated `prompt_tokens` /
 *   `completion_tokens` as fallback), only safe non-negative integers. An `invoke_*` span maps its
 *   own usage; a `chat` span is an LLM call that `dedup` sums into the turn when the turn span has
 *   none. Model: `gen_ai.response.model`, else `gen_ai.request.model`.
 *
 * Confidence is `declared` (the emitter said it, nobody observed it), method `attribute`.
 */

const ADAPTER = "otel-genai";
const VERSION = "3";

/** Custody hash of the retrieved documents, made at the edge (S6). */
const CUSTODY_DOCUMENTS = "ctxflow.custody.hmac.gen_ai.retrieval.documents";

/** Operations of a model call; an LLM call is not a turn, `dedup` sums its usage into the turn. */
const LLM_OPERATIONS: ReadonlySet<string> = new Set([
  "chat",
  "text_completion",
  "generate_content",
]);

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

const EXECUTE_TOOL_PREFIX = `${OPERATION_EXECUTE_TOOL} `;

/** Name of the tool of an `execute_tool` span: the attribute, else the span name suffix. */
function toolName(input: AdapterInput): string {
  const named = str(input, "gen_ai.tool.name");
  if (named !== undefined) return named;
  const { name } = input.span;
  const suffix = name.startsWith(EXECUTE_TOOL_PREFIX)
    ? nonEmpty(name.slice(EXECUTE_TOOL_PREFIX.length).trim())
    : undefined;
  return suffix ?? "unknown";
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

/** Input and output tokens of a span (current names, then the deprecated ones). */
function tokensOf(input: AdapterInput): {
  tokensIn?: number;
  tokensOut?: number;
} {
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
  return {
    ...(tokensIn === undefined ? {} : { tokensIn }),
    ...(tokensOut === undefined ? {} : { tokensOut }),
  };
}

/** Model the span reports: the one that answered, else the one asked for. */
function modelOf(input: AdapterInput): { model?: string } {
  const model =
    str(input, "gen_ai.response.model") ?? str(input, "gen_ai.request.model");
  return model === undefined ? {} : { model };
}

/** Agent key: `gen_ai.agent.id`, else `gen_ai.agent.name`, else `service.name` (never `unknown_service:*`). */
function agentKeyOf(input: AdapterInput): string | undefined {
  const service = nonEmpty(input.resourceAttributes.string("service.name"));
  return firstNonEmpty(
    input.spanAttributes.string(GEN_AI_AGENT_ID),
    input.spanAttributes.string("gen_ai.agent.name"),
    service?.startsWith("unknown_service") === true ? undefined : service,
  );
}

/** Per-span state shared by the steps of `normalize`. */
interface Ctx {
  input: AdapterInput;
  out: Entities;
  prov: Provenance;
  startedAt: Date;
  endedAt: Date;
  signal: (kind: SignalDraft["signal"]) => void;
}

/** Agent (turn spans only), principal and conversation of the span; S2. */
function addIdentity(ctx: Ctx, isTurn: boolean): string | undefined {
  const { input, out, prov } = ctx;
  const attrs = input.spanAttributes;
  const conversationKey = firstNonEmpty(
    attrs.string(GEN_AI_CONVERSATION_ID),
    attrs.string(SESSION_ID),
  );
  const userRef = firstNonEmpty(
    attrs.string(USER_ID),
    attrs.string("enduser.id"),
  );
  const agentKey = agentKeyOf(input);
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
      firstSeen: ctx.startedAt,
      lastSeen: ctx.endedAt,
      prov,
    });
  }
  if (conversationKey !== undefined || userRef !== undefined) ctx.signal("S2");
  return conversationKey;
}

function addTurn(ctx: Ctx, conversationKey: string | undefined): void {
  const { input } = ctx;
  const agentKey = agentKeyOf(input);
  ctx.out.turns.push({
    traceId: input.span.traceId,
    rootSpanId: input.span.spanId,
    parentSpanId: input.span.parentSpanId,
    kind: "agent",
    ...(agentKey === undefined ? {} : { serviceName: agentKey }),
    ...(conversationKey === undefined ? {} : { conversationKey }),
    startedAt: ctx.startedAt,
    endedAt: ctx.endedAt,
    ...tokensOf(input),
    ...modelOf(input),
    status: spanStatus(input),
    prov: ctx.prov,
  });
  ctx.signal("S1");
}

function addTool(ctx: Ctx, kind: ToolKind): void {
  const { input } = ctx;
  const pair = pairId(input);
  ctx.out.toolCalls.push({
    traceId: input.span.traceId,
    spanRef: input.span.spanId,
    parentSpanId: input.span.parentSpanId,
    toolName: kind === "retrieval" ? RETRIEVAL_SPAN : toolName(input),
    kind,
    side: input.span.kind === 2 ? "server" : "client",
    startedAt: ctx.startedAt,
    endedAt: ctx.endedAt,
    status: spanStatus(input),
    ...(pair === undefined ? {} : { pairId: pair }),
    prov: ctx.prov,
  });
  ctx.signal("S3");
  if (kind === "retrieval" && input.spanAttributes.has(CUSTODY_DOCUMENTS)) {
    ctx.signal("S6");
  }
}

function addLlm(ctx: Ctx): void {
  const { input } = ctx;
  ctx.out.llmCalls.push({
    traceId: input.span.traceId,
    spanId: input.span.spanId,
    parentSpanId: input.span.parentSpanId,
    startedAt: ctx.startedAt,
    endedAt: ctx.endedAt,
    ...tokensOf(input),
    ...modelOf(input),
    prov: ctx.prov,
  });
}

export const otelGenAiAdapter: Adapter = {
  name: ADAPTER,
  version: VERSION,
  dialect: "otel-genai",
  // The attribute names used here are stable across the schema URLs seen in the wild (1.3x.x and
  // semantic-conventions-genai 0.1.0), so every version (or none) is accepted.
  supports: () => true,
  normalize(input) {
    const { seq, span } = input;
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
    const ctx: Ctx = {
      input,
      out,
      prov,
      startedAt,
      endedAt: nanoToDate(span.endTimeUnixNano),
      signal: (kind) => {
        out.signals.push({ signal: kind, seenAt: startedAt, prov });
      },
    };
    const isTurn = op?.startsWith("invoke_") === true;
    const conversationKey = addIdentity(ctx, isTurn);
    if (isTurn) addTurn(ctx, conversationKey);
    else if (op === OPERATION_EXECUTE_TOOL) addTool(ctx, "tool");
    else if (op === "retrieval") addTool(ctx, "retrieval");
    else if (op !== undefined && LLM_OPERATIONS.has(op)) addLlm(ctx);
    return out;
  },
};
