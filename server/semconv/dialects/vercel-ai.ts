import {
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

/**
 * vercel-ai 6.0.347 (`ai` npm package, telemetry of 6.x and earlier): content patterns reviewed against the span attributes that `generateText`, `streamText`, `generateObject`, `streamObject`, `embed`, `embedMany` and `rerank` record in dist/index.mjs of the package.
 *
 * 2026-12-14. Version is the latest 6.x release of `ai` (6.0.347). Read every `ai.*` attribute that the package sets, and the `recordInputs` / `recordOutputs` switches: the keys below that hold prompts, answers, tool arguments and results are the ones the SDK records unless the caller turns them off. Metadata (`ai.telemetry.metadata.<key>`) is flattened one attribute per key, user-defined and free text, so it is `drop`. `ai.settings.stopSequences` is literal text. Left out on purpose: `ai.model.*`, `ai.operationId`, `ai.telemetry.functionId`, `ai.toolCall.name` and `.id`, `ai.response.finishReason`, `.id`, `.model`, `.timestamp`, the stream timings, the `ai.usage.*` counters and the other `ai.settings.*` numbers.
 */
/** The ingest gate matches the patterns against the key in lower case, so a pattern is written in lower case. */
const content: Dialect["content"] = [
  {
    pattern: "ai.prompt",
    brief:
      "Prompt of a call: the whole input, the messages, the tool definitions and the tool choice (`ai.prompt`, `.messages`, `.tools`, `.toolChoice`).",
  },
  { pattern: "ai.response.text", brief: "Text the model returned." },
  {
    pattern: "ai.response.reasoning",
    brief: "Reasoning the model returned.",
  },
  {
    pattern: "ai.response.object",
    brief: "Object a generateObject or streamObject call returned.",
  },
  {
    pattern: "ai.response.toolcalls",
    brief: "Tool calls the model asked for, with their arguments.",
  },
  {
    pattern: "ai.response.providermetadata",
    brief: "Provider-specific response metadata, free-form JSON.",
  },
  { pattern: "ai.toolcall.args", brief: "Arguments of a tool call." },
  { pattern: "ai.toolcall.result", brief: "Result of a tool call." },
  {
    pattern: "ai.schema",
    brief:
      "JSON schema of a structured output, with its name and description (`ai.schema`, `.name`, `.description`).",
  },
  {
    pattern: "ai.settings.stopsequences",
    brief: "Stop sequences of the call; literal text.",
  },
  {
    pattern: "ai.telemetry.metadata",
    brief:
      "Metadata the caller passed to the telemetry settings, one attribute per key; free text.",
  },
  { pattern: "ai.value", brief: "Value that was embedded." },
  { pattern: "ai.values", brief: "Values that were embedded." },
  {
    pattern: "ai.embedding",
    brief: "Embedding vector of one value; it can be inverted to its text.",
  },
  {
    pattern: "ai.embeddings",
    brief: "Embedding vectors of many values; they can be inverted to text.",
  },
  { pattern: "ai.documents", brief: "Documents given to a rerank call." },
  { pattern: "ai.ranking", brief: "Ranking a rerank call returned." },
];

const toInt: Transform = { kind: "to_int" };
const OPERATION = "ai.operationId";

/**
 * The Vercel AI SDK telemetry (`experimental_telemetry`), 6.x and earlier. Each call opens an outer span
 * (`ai.generateText`, `ai.streamText`, ...) and, per model step, an inner one (`ai.generateText.doGenerate`,
 * `ai.streamText.doStream`, ...); the outer one carries the total usage of its steps. Only the inner spans are
 * model calls (`ctxflow.llm.operation`), so the usage is counted once: the outer span keeps its tokens as the
 * usage of its own span, which the turn reads only when no model call under it reports any. `ai.toolCall` is a tool
 * call. Embeddings and rerank are not model calls. The inner spans of 6.x also carry `gen_ai.*` usage and model names; the `otel-genai` dialect is read first and gives the same values.
 */
const compat: Dialect["compat"] = [
  {
    source: OPERATION,
    target: LLM_OPERATION,
    transform: {
      kind: "enum",
      values: {
        "ai.generateText.doGenerate": "llm",
        "ai.streamText.doStream": "llm",
        "ai.generateObject.doGenerate": "llm",
        "ai.streamObject.doStream": "llm",
      },
    },
  },
  { source: "ai.response.model", target: LLM_MODEL },
  { source: "ai.model.id", target: LLM_MODEL },
  { source: "ai.model.provider", target: LLM_PROVIDER },
  {
    source: "ai.usage.inputTokens",
    target: LLM_TOKENS_INPUT,
    transform: toInt,
  },
  {
    source: "ai.usage.promptTokens",
    target: LLM_TOKENS_INPUT,
    transform: toInt,
  },
  {
    source: "ai.usage.outputTokens",
    target: LLM_TOKENS_OUTPUT,
    transform: toInt,
  },
  {
    source: "ai.usage.completionTokens",
    target: LLM_TOKENS_OUTPUT,
    transform: toInt,
  },
  {
    source: "ai.usage.inputTokenDetails.cacheReadTokens",
    target: LLM_TOKENS_CACHE_READ,
    transform: toInt,
  },
  {
    source: "ai.usage.cachedInputTokens",
    target: LLM_TOKENS_CACHE_READ,
    transform: toInt,
  },
  {
    source: "ai.usage.inputTokenDetails.cacheWriteTokens",
    target: LLM_TOKENS_CACHE_WRITE,
    transform: toInt,
  },
  {
    source: "ai.usage.outputTokenDetails.reasoningTokens",
    target: LLM_TOKENS_REASONING,
    transform: toInt,
  },
  {
    source: "ai.usage.reasoningTokens",
    target: LLM_TOKENS_REASONING,
    transform: toInt,
  },
  {
    source: OPERATION,
    target: TOOL_KIND,
    transform: { kind: "enum", values: { "ai.toolCall": "tool" } },
  },
  { source: "ai.toolCall.name", target: CTXFLOW_TOOL_NAME },
  { source: "ai.toolCall.id", target: TOOL_CALL_ID },
];

export const vercel_ai: Dialect = {
  name: "vercel-ai",
  version: "6.0.347",
  spec: "https://www.npmjs.com/package/ai/v/6.0.347",
  content,
  compat,
};
