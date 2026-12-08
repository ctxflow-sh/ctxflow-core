import {
  AGENT_NAME,
  AGENT_OPERATION,
  CONVERSATION_ID,
  CTXFLOW_TOOL_NAME,
  END_USER_ID,
  LLM_OPERATION,
  LLM_TOKENS_CACHE_WRITE,
  LLM_TOKENS_REASONING,
  TOOL_KIND,
} from "../generated.ts";
import type { Dialect, Transform } from "./types.ts";
import { when } from "./types.ts";

/**
 * openllmetry 0.5.2: content patterns reviewed against https://github.com/traceloop/openllmetry/tree/009f13fff4fe706c9f8d0654309758275387a782/packages/opentelemetry-semantic-conventions-ai
 *
 * 2026-11-21. Version is opentelemetry-semantic-conventions-ai 0.5.2 (the package is not tagged; the spec URL pins commit 009f13f, the last change of its `version.py`). Read SpanAttributes and EventAttributes of opentelemetry/semconv_ai/__init__.py and MIGRATION.md. The package defines only the prefix `gen_ai.prompt` and `gen_ai.completion`; the per-message keys (`.<i>.content`, `.<i>.tool_calls.<j>.arguments`, ...) are read from the instrumentation code at traceloop/openllmetry tag 0.47.5 (openai, anthropic, bedrock, google-generativeai). Instrumentations on main already emit the OTel `gen_ai.input.messages`, `gen_ai.output.messages` and `gen_ai.system_instructions`, so this map repeats them to be complete on its own. Filters (`where`, `where_document`, `filter`) are dropped because they can hold literal text. Left out on purpose: `traceloop.prompt.managed`/`key`/`version*`, `llm.request.functions.*` (tool definitions), `gen_ai.request.structured_output_schema`, `mcp.session.init_options`.
 */
export const content: Dialect["content"] = [
  {
    pattern: "traceloop.entity.input",
    brief: "Input of a workflow, task, agent or tool span (JSON).",
  },
  {
    pattern: "traceloop.entity.output",
    brief: "Output of a workflow, task, agent or tool span (JSON).",
  },
  {
    pattern: "traceloop.prompt.template",
    brief: "Prompt template text of a managed prompt.",
  },
  {
    pattern: "traceloop.prompt.template_variables",
    brief: "Values applied to the prompt template.",
  },
  { pattern: "gen_ai.task.input", brief: "Input of a GenAI task span." },
  { pattern: "gen_ai.task.output", brief: "Output of a GenAI task span." },
  {
    pattern: "gen_ai.prompt",
    brief:
      "Prompt messages of the legacy format (`.<i>.content`, `.<i>.tool_calls.<j>.arguments`); the prefix also covers `.name` and `.version` (accepted over-masking).",
  },
  {
    pattern: "gen_ai.completion",
    brief:
      "Completions of the legacy format (`.<i>.content`, `.refusal`, `.tool_calls.<j>.arguments`, thinking text).",
  },
  {
    pattern: "gen_ai.input.messages",
    brief:
      "Chat history, as the instrumentations on main emit it (OTel GenAI).",
  },
  {
    pattern: "gen_ai.output.messages",
    brief:
      "Messages returned by the model, as the instrumentations on main emit them (OTel GenAI).",
  },
  {
    pattern: "gen_ai.system_instructions",
    brief:
      "System instructions, as the instrumentations on main emit them (OTel GenAI).",
  },
  {
    pattern: "gen_ai.content.completion.chunk",
    brief: "Streamed completion chunk.",
  },
  {
    pattern: "llm.content.completion.chunk",
    brief: "Streamed completion chunk (name before 0.5.0).",
  },
  { pattern: "mcp.request.argument", brief: "Arguments of an MCP request." },
  { pattern: "mcp.response.value", brief: "Value of an MCP response." },
  { pattern: "db.marqo.search.query", brief: "Query text of a Marqo search." },
  {
    pattern: "pinecone.query.queries",
    brief: "Query vectors or texts of a Pinecone query.",
  },
  {
    pattern: "db.query.result.document",
    brief: "Document of a vector DB query result (event attribute).",
  },
  {
    pattern: "db.search.result.entity",
    brief: "Entity (fields) of a vector DB search result (event attribute).",
  },
  {
    pattern: "db.query.embeddings.vector",
    brief:
      "Query vector of a vector DB query (event attribute); it can be inverted to its text.",
  },
  {
    pattern: "db.search.embeddings.vector",
    brief:
      "Query vector of a vector DB search (event attribute); it can be inverted to its text.",
  },
  {
    pattern: "db.query.result.vector",
    brief:
      "Vector of a vector DB query result (event attribute); it can be inverted to its text.",
  },
  {
    pattern: "pinecone.query.filter",
    brief: "Metadata filter of a Pinecone query; it can hold literal text.",
  },
  {
    pattern: "db.chroma.delete.where",
    brief: "Metadata filter of a Chroma delete.",
  },
  { pattern: "db.chroma.get.where", brief: "Metadata filter of a Chroma get." },
  {
    pattern: "db.chroma.query.where",
    brief: "Metadata filter of a Chroma query.",
  },
  {
    pattern: "db.chroma.delete.where_document",
    brief: "Document text filter of a Chroma delete.",
  },
  {
    pattern: "db.chroma.get.where_document",
    brief: "Document text filter of a Chroma get.",
  },
  {
    pattern: "db.chroma.query.where_document",
    brief: "Document text filter of a Chroma query.",
  },
  {
    pattern: "db.milvus.delete.filter",
    brief: "Filter expression of a Milvus delete; it can hold literal text.",
  },
  {
    pattern: "db.milvus.query.filter",
    brief: "Filter expression of a Milvus query; it can hold literal text.",
  },
  {
    pattern: "db.milvus.search.filter",
    brief: "Filter expression of a Milvus search; it can hold literal text.",
  },
  {
    pattern: "db.query.result.metadata",
    kind: "filter",
    brief: "Metadata of a vector DB query result (event attribute).",
  },
  {
    pattern: "traceloop.association.properties",
    kind: "filter",
    brief: "User-defined association properties of a span.",
  },
];

const SPAN_KIND = "traceloop.span.kind";
const toInt: Transform = { kind: "to_int" };

/**
 * OpenLLMetry (Traceloop). `traceloop.span.kind` is `workflow`, `task`, `agent` or `tool`: an agent is an agent
 * invocation, a tool a tool call (its name is `traceloop.entity.name`). A model call is told by `llm.request.type`.
 * Model, provider and token names are the GenAI ones (`gen_ai.request.model`, `gen_ai.system`,
 * `gen_ai.usage.prompt_tokens`, ...) and are read by the otel-genai rows; only the keys that are Traceloop's own are here.
 * The association properties (`session_id`, `user_id`) are written on every span of the context.
 */
export const compat: Dialect["compat"] = [
  {
    source: "traceloop.association.properties.session_id",
    target: CONVERSATION_ID,
  },
  { source: "traceloop.association.properties.user_id", target: END_USER_ID },
  {
    source: SPAN_KIND,
    target: AGENT_OPERATION,
    transform: { kind: "enum", values: { agent: "invoke" } },
  },
  {
    source: "traceloop.entity.name",
    when: [when.equals(SPAN_KIND, "agent")],
    target: AGENT_NAME,
  },
  {
    source: SPAN_KIND,
    target: TOOL_KIND,
    transform: { kind: "enum", values: { tool: "tool" } },
  },
  {
    source: "traceloop.entity.name",
    when: [when.equals(SPAN_KIND, "tool")],
    target: CTXFLOW_TOOL_NAME,
  },
  {
    source: "llm.request.type",
    target: LLM_OPERATION,
    transform: {
      kind: "enum",
      values: { chat: "chat", completion: "text_completion" },
    },
  },
  {
    source: "gen_ai.usage.cache_creation.input_tokens",
    target: LLM_TOKENS_CACHE_WRITE,
    transform: toInt,
  },
  {
    source: "gen_ai.usage.reasoning_tokens",
    target: LLM_TOKENS_REASONING,
    transform: toInt,
  },
];

export const openllmetry: Dialect = {
  name: "openllmetry",
  version: "0.5.2",
  spec: "https://github.com/traceloop/openllmetry/tree/009f13fff4fe706c9f8d0654309758275387a782/packages/opentelemetry-semantic-conventions-ai",
  content,
  compat,
};
