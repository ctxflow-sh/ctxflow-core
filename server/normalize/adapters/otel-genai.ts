import {
  emptyEntities,
  type Adapter,
  type AdapterInput,
  type Entities,
  type Provenance,
  type ToolKind,
} from "../types";
import {
  nanoToDate,
  firstNonEmpty,
  isRemoteCall,
  mcpServerName,
  nonEmpty,
  tokenCount,
  UNKNOWN_MCP_SERVER,
} from "../values";
import { titleOf } from "../../semconv";
import { declaresRecordRead } from "../data-records";
import { UNNAMED_TOOL } from "../../../shared/agent-read";
import { parseDeclaredOperation } from "../../../shared/operation-access";
import {
  CONVERSATION_TITLE,
  DATA_OPERATION,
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
 * `gen_ai.tool.call.result`, `gen_ai.retrieval.documents`...) never reach the ledger (the ingest splits them off), so
 * the adapter cannot read them; ids such as `gen_ai.tool.call.id` do arrive. Empty strings count
 * as absent for every key.
 *
 * | Input                                              | Output                                   |
 * | -------------------------------------------------- | ---------------------------------------- |
 * | `gen_ai.operation.name` = `invoke_*` (agent, workflow, runner...) | turn candidate (+ agent)  |
 * | `execute_tool`, `retrieval`                        | tool call (kind tool / retrieval)        |
 * | `chat`, `text_completion`, `generate_content`      | LLM call (model, usage)                  |
 * | `gen_ai.conversation.id`, else `session.id`        | conversation (+ principal)               |
 * | `user.id`, else `enduser.id`                       | principal                                |
 *
 * Rules:
 * - Every `invoke_*` span is a turn candidate; `dedup` keeps the outermost (root) one per trace.
 * - Agent key: `gen_ai.agent.id` (stable), else `gen_ai.agent.name`, else `service.name` (never
 *   `unknown_service:*`).
 * - The conversation carries no agent: a span cannot tell whether it is the outermost agent
 *   (multi-agent traces would let the last sub-agent win). The store derives it from the turn.
 * - Tool call `side`: span kind SERVER (2) is `server`, else `client`. `pairId` is
 *   `gen_ai.tool.call.id`, else for MCP `mcp.session.id` + `jsonrpc.request.id`
 *   (a bare JSON-RPC id is not a pair id; `dedup` pairs the sides by the span tree). An MCP `tools/call`
 *   span without `gen_ai.operation.name` (the client side of the Python SDK) is a tool call too.
 * - Tokens: `gen_ai.usage.input_tokens` / `output_tokens` (deprecated `prompt_tokens` /
 *   `completion_tokens` as fallback), only safe non-negative integers. An `invoke_*` span maps its
 *   own usage; a `chat` span is an LLM call that `dedup` sums into the turn when the turn span has
 *   none. Model: `gen_ai.response.model`, else `gen_ai.request.model`.
 *
 * Confidence is `declared` (the emitter said it, nobody observed it), method `attribute`.
 */

const ADAPTER = "otel-genai";
// 7: a tool span that declares a C7 record read (`ctxflow.data.*`) is a retrieval call.
// 8: an MCP `tools/call` names its server (6-2, D19).
// 9: a tool span carries `ctxflow.data.operation` (6-2, D13).
// 10: a tool that returns C7 records and has no child operation is observed `read` (6-2, D17).
// 11: the MCP server address also reads `net.peer.port` (6-2, D19).
// 12: the usage drafts carry the cache and reasoning sub-counts and the provider.
const VERSION = "12";

/** Operations of a model call; an LLM call is not a turn, `dedup` sums its usage into the turn. */
export const LLM_OPERATIONS: ReadonlySet<string> = new Set([
  "chat",
  "text_completion",
  "generate_content",
]);

/** Operations whose HTTP client children are the transport of a model call (6-2 R2). */
export const MODEL_TRANSPORT_OPERATIONS: ReadonlySet<string> = new Set([
  ...LLM_OPERATIONS,
  "embeddings",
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

/** `mcp.method.name` of an MCP tool call (client and server span). */
const MCP_TOOLS_CALL = "tools/call";

/** Marker before the tool in an MCP tool call span name: `MCP send tools/call <tool>` (client) or `tools/call <tool>` (server). */
const MCP_TOOL_MARK = "tools/call ";

/** Tool of an MCP tool call span name; the prefix before the marker is empty or `MCP <verb> `. */
function mcpToolOfSpanName(name: string): string | undefined {
  const at = name.indexOf(MCP_TOOL_MARK);
  if (at < 0) return undefined;
  const prefix = name.slice(0, at);
  const verb = prefix.slice("MCP ".length, -1);
  const known =
    prefix === "" ||
    (prefix.startsWith("MCP ") &&
      prefix.endsWith(" ") &&
      verb !== "" &&
      !verb.includes(" "));
  return known
    ? nonEmpty(name.slice(at + MCP_TOOL_MARK.length).trim())
    : undefined;
}

/** True for an MCP `tools/call` span (client or server): such a span is a tool call without `gen_ai.operation.name`. */
function isMcpToolCall(input: AdapterInput): boolean {
  return str(input, "mcp.method.name") === MCP_TOOLS_CALL;
}

/** Name of the tool of a tool span: the attribute, else the span name (`execute_tool <tool>` or an MCP `tools/call <tool>` form). */
function toolName(input: AdapterInput): string {
  const named = str(input, "gen_ai.tool.name");
  if (named !== undefined) return named;
  const { name } = input.span;
  if (/^execute_tool\s/.test(name)) {
    return (
      nonEmpty(name.slice(OPERATION_EXECUTE_TOOL.length).trim()) ?? "unknown"
    );
  }
  return mcpToolOfSpanName(name) ?? UNNAMED_TOOL;
}

/**
 * Id that pairs the tool call with its twin: the model's call id, else the MCP JSON-RPC id
 * together with the MCP session id. A JSON-RPC id is unique only inside one session (a client that
 * opens a session per call sends id 2 every time), so without a session id there is no explicit
 * pair id and `dedup` pairs the client and server sides by the span tree.
 */
export function pairId(input: AdapterInput): string | undefined {
  const callId = str(input, "gen_ai.tool.call.id");
  if (callId !== undefined) return callId;
  const session = str(input, "mcp.session.id");
  if (session === undefined) return undefined;
  const rpc =
    str(input, "jsonrpc.request.id") ??
    count(input, "jsonrpc.request.id")?.toString();
  return rpc === undefined ? undefined : `${session}:${rpc}`;
}

function spanStatus(input: AdapterInput): "ok" | "error" | "unset" {
  if (input.span.status.code === 2 || input.spanAttributes.has("error.type")) {
    return "error";
  }
  return input.span.status.code === 1 ? "ok" : "unset";
}

/** The usage keys of a span that carry a count: `[draft field, keys in order of preference]`. */
const USAGE_KEYS = [
  ["tokensIn", ["gen_ai.usage.input_tokens", "gen_ai.usage.prompt_tokens"]],
  [
    "tokensOut",
    ["gen_ai.usage.output_tokens", "gen_ai.usage.completion_tokens"],
  ],
  ["tokensCacheRead", ["gen_ai.usage.cache_read.input_tokens"]],
  ["tokensCacheWrite", ["gen_ai.usage.cache_write.input_tokens"]],
  ["tokensReasoning", ["gen_ai.usage.reasoning.output_tokens"]],
] as const;

/**
 * Tokens of a span (current names, then the deprecated ones) and the provider (`gen_ai.provider.name`,
 * else the deprecated `gen_ai.system`). Cache and reasoning tokens are sub-counts of the input and
 * output ones, kept as reported.
 */
function tokensOf(input: AdapterInput): {
  tokensIn?: number;
  tokensOut?: number;
  tokensCacheRead?: number;
  tokensCacheWrite?: number;
  tokensReasoning?: number;
  provider?: string;
} {
  const provider =
    str(input, "gen_ai.provider.name") ?? str(input, "gen_ai.system");
  return {
    ...Object.fromEntries(
      USAGE_KEYS.flatMap(([field, keys]) => {
        const n = count(input, ...keys);
        return n === undefined ? [] : [[field, n]];
      }),
    ),
    ...(provider === undefined ? {} : { provider }),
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
    const title = titleOf(attrs.string(CONVERSATION_TITLE));
    out.conversations.push({
      conversationKey,
      ...(userRef === undefined ? {} : { userRef }),
      ...(title === undefined ? {} : { title }),
      firstSeen: ctx.startedAt,
      lastSeen: ctx.endedAt,
      prov,
    });
  }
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
}

/** MCP server of a `tools/call` span (D19); undefined when the span is not an MCP call. */
function mcpServerOf(input: AdapterInput): string | undefined {
  if (!isMcpToolCall(input)) return undefined;
  const side = input.span.kind === 2 ? "server" : "client";
  const port =
    input.spanAttributes.number("server.port") ??
    input.spanAttributes.number("net.peer.port");
  return (
    mcpServerName(
      side,
      nonEmpty(input.resourceAttributes.string("service.name")),
      str(input, "server.address") ?? str(input, "net.peer.name"),
      port !== undefined && Number.isInteger(port) && port >= 0 && port <= 65535
        ? port
        : undefined,
    ) ?? UNKNOWN_MCP_SERVER
  );
}

function addTool(ctx: Ctx, kind: ToolKind, named = false): void {
  const { input } = ctx;
  const pair = pairId(input);
  const serverName = mcpServerOf(input);
  const declared = parseDeclaredOperation(str(input, DATA_OPERATION));
  ctx.out.toolCalls.push({
    traceId: input.span.traceId,
    spanRef: input.span.spanId,
    parentSpanId: input.span.parentSpanId,
    toolName: kind === "retrieval" && !named ? RETRIEVAL_SPAN : toolName(input),
    kind,
    side: input.span.kind === 2 ? "server" : "client",
    remote: isRemoteCall(input.span.kind, input.spanAttributes.keys()),
    startedAt: ctx.startedAt,
    endedAt: ctx.endedAt,
    status: spanStatus(input),
    ...(pair === undefined ? {} : { pairId: pair }),
    ...(serverName === undefined ? {} : { serverName }),
    ...(declared === undefined ? {} : { declaredOperation: declared }),
    prov: ctx.prov,
  });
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
    };
    const isTurn = op?.startsWith("invoke_") === true;
    const conversationKey = addIdentity(ctx, isTurn);
    if (isTurn) addTurn(ctx, conversationKey);
    else if (
      op === OPERATION_EXECUTE_TOOL ||
      (op === undefined && isMcpToolCall(input))
    )
      addTool(
        ctx,
        declaresRecordRead(input.spanAttributes) ? "retrieval" : "tool",
        true,
      );
    else if (op === "retrieval") addTool(ctx, "retrieval");
    else if (op !== undefined && LLM_OPERATIONS.has(op)) addLlm(ctx);
    return out;
  },
};
