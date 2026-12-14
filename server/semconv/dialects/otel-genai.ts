import {
  AGENT_ID,
  AGENT_NAME,
  AGENT_OPERATION,
  CONVERSATION_ID,
  CALL_OPERATION,
  CALL_PAIR_ID,
  CALL_PROTOCOL,
  CALL_TARGET,
  CTXFLOW_TOOL_NAME,
  LLM_MODEL,
  LLM_OPERATION,
  LLM_PROVIDER,
  LLM_TOKENS_CACHE_READ,
  LLM_TOKENS_CACHE_WRITE,
  LLM_TOKENS_INPUT,
  LLM_TOKENS_OUTPUT,
  LLM_TOKENS_REASONING,
  TOOL_CALL_ID,
  TOOL_KIND,
} from "../generated.ts";
import type { Dialect, Transform } from "./types.ts";
import { when } from "./types.ts";

/**
 * otel-genai 0.1.0: content patterns reviewed against https://github.com/open-telemetry/semantic-conventions-genai/blob/v0.1.0/docs/registry/attributes/gen-ai.md
 *
 * 2026-11-21. Version is the latest release of open-telemetry/semantic-conventions-genai (v0.1.0, released 2026-11-21). The GenAI conventions moved there; in open-telemetry/semantic-conventions v1.45.0 (latest) the `gen_ai.*` registry entries only point to the new repository. Read all of docs/registry/attributes/gen-ai.md, mcp.md, a2a.md, openai.md and aws.md at v0.1.0, and the deprecated `gen_ai.prompt` and `gen_ai.completion` in semantic-conventions v1.45.0 model/gen-ai/deprecated. Left out on purpose: `gen_ai.tool.definitions`, `gen_ai.tool.description`, `gen_ai.*_ref` (URIs of external storage, not content), `gen_ai.conversation.id`, ids, counters and settings.
 */
const content: Dialect["content"] = [
  {
    pattern: "gen_ai.input.messages",
    brief: "Chat history given to the model (structured, any type).",
  },
  {
    pattern: "gen_ai.output.messages",
    brief: "Messages returned by the model (structured, any type).",
  },
  {
    pattern: "gen_ai.system_instructions",
    brief: "System message or instructions given to the model.",
  },
  {
    pattern: "gen_ai.tool.call.arguments",
    brief: "Arguments passed to a tool call.",
  },
  {
    pattern: "gen_ai.tool.call.result",
    brief: "Result returned by a tool call.",
  },
  {
    pattern: "gen_ai.retrieval.documents",
    brief: "Documents returned by a retrieval.",
  },
  {
    pattern: "gen_ai.retrieval.query.text",
    brief: "Query text of a retrieval.",
  },
  {
    pattern: "gen_ai.memory.query.text",
    brief: "Query text used to search memories.",
  },
  {
    pattern: "gen_ai.memory.records",
    brief: "Memory records stored or retrieved.",
  },
  {
    pattern: "gen_ai.prompt.variables",
    brief: "Values passed to a prompt template.",
  },
  {
    pattern: "gen_ai.evaluation.explanation",
    brief:
      "Free-form explanation of an evaluator; it can quote the evaluated content.",
  },
  {
    pattern: "gen_ai.prompt",
    brief:
      "Deprecated and removed in the registry; older producers send the prompt here. The prefix also covers `gen_ai.prompt.name` and `.version` (accepted over-masking).",
  },
  {
    pattern: "gen_ai.completion",
    brief:
      "Deprecated and removed in the registry; older producers send the completion here.",
  },
];

/** `gen_ai.operation.name` of an agent invocation: `invoke_agent`, `invoke_workflow`, ... */
const INVOKE = when.prefix("gen_ai.operation.name", "invoke_");
const toInt: Transform = { kind: "to_int" };

/**
 * The OTel GenAI conventions. Operations: `invoke_*` is an agent invocation, `execute_tool` and `retrieval` a tool
 * call, `chat`, `text_completion` and `generate_content` a model call (`embeddings` is not an LLM call). An MCP
 * `tools/call` span is a tool call too, with or without `gen_ai.operation.name`. The deprecated token names
 * (`prompt_tokens`, `completion_tokens`) and `gen_ai.system` come after the current ones.
 * `gen_ai.agent.*` is read only on an invocation span: Traceloop stamps `gen_ai.agent.name` on every span of a context.
 */
const compat: Dialect["compat"] = [
  { source: "gen_ai.conversation.id", target: CONVERSATION_ID },
  {
    source: "gen_ai.operation.name",
    target: AGENT_OPERATION,
    transform: { kind: "enum", values: { "invoke_*": "invoke" } },
  },
  { source: "gen_ai.agent.id", when: [INVOKE], target: AGENT_ID },
  { source: "gen_ai.agent.name", when: [INVOKE], target: AGENT_NAME },
  // A workflow invocation (the root of a Google ADK run) names itself by `gen_ai.workflow.name`; its agent is a child span.
  {
    source: "gen_ai.workflow.name",
    when: [when.equals("gen_ai.operation.name", "invoke_workflow")],
    target: AGENT_NAME,
  },
  {
    source: "gen_ai.operation.name",
    target: TOOL_KIND,
    transform: {
      kind: "enum",
      values: { execute_tool: "tool", retrieval: "retrieval" },
    },
  },
  {
    source: "mcp.method.name",
    when: [
      when.equals("mcp.method.name", "tools/call"),
      when.absent("gen_ai.operation.name"),
    ],
    target: TOOL_KIND,
    transform: { kind: "const", value: "tool" },
  },
  // MCP (the GenAI conventions' `mcp.*`, with the JSON-RPC id): an MCP request is an application call.
  {
    source: "mcp.method.name",
    target: CALL_PROTOCOL,
    transform: { kind: "const", value: "mcp" },
  },
  { source: "mcp.method.name", target: CALL_OPERATION },
  { source: "mcp.resource.uri", target: CALL_TARGET },
  {
    source: "mcp.session.id",
    target: CALL_PAIR_ID,
    transform: { kind: "join", with: "jsonrpc.request.id", separator: ":" },
  },
  { source: "gen_ai.tool.name", target: CTXFLOW_TOOL_NAME },
  { source: "gen_ai.tool.call.id", target: TOOL_CALL_ID },
  {
    source: "gen_ai.operation.name",
    target: LLM_OPERATION,
    transform: {
      kind: "enum",
      values: {
        chat: "chat",
        text_completion: "text_completion",
        generate_content: "generate_content",
      },
    },
  },
  { source: "gen_ai.response.model", target: LLM_MODEL },
  { source: "gen_ai.request.model", target: LLM_MODEL },
  { source: "gen_ai.provider.name", target: LLM_PROVIDER },
  { source: "gen_ai.system", target: LLM_PROVIDER },
  {
    source: "gen_ai.usage.input_tokens",
    target: LLM_TOKENS_INPUT,
    transform: toInt,
  },
  {
    source: "gen_ai.usage.prompt_tokens",
    target: LLM_TOKENS_INPUT,
    transform: toInt,
  },
  {
    source: "gen_ai.usage.output_tokens",
    target: LLM_TOKENS_OUTPUT,
    transform: toInt,
  },
  {
    source: "gen_ai.usage.completion_tokens",
    target: LLM_TOKENS_OUTPUT,
    transform: toInt,
  },
  {
    source: "gen_ai.usage.cache_read.input_tokens",
    target: LLM_TOKENS_CACHE_READ,
    transform: toInt,
  },
  {
    source: "gen_ai.usage.cache_creation.input_tokens",
    target: LLM_TOKENS_CACHE_WRITE,
    transform: toInt,
  },
  {
    source: "gen_ai.usage.cache_write.input_tokens",
    target: LLM_TOKENS_CACHE_WRITE,
    transform: toInt,
  },
  {
    source: "gen_ai.usage.reasoning.output_tokens",
    target: LLM_TOKENS_REASONING,
    transform: toInt,
  },
];

export const otel_genai: Dialect = {
  name: "otel-genai",
  version: "0.1.0",
  spec: "https://github.com/open-telemetry/semantic-conventions-genai/blob/v0.1.0/docs/registry/attributes/gen-ai.md",
  content,
  compat,
};
