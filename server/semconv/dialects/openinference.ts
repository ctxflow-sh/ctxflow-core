import {
  AGENT_BACKEND,
  AGENT_OPERATION,
  CTXFLOW_TOOL_NAME,
  LLM_MODEL,
  LLM_OPERATION,
  LLM_PROVIDER,
  LLM_TOKENS_CACHE_READ,
  LLM_TOKENS_CACHE_WRITE,
  LLM_TOKENS_INPUT,
  LLM_TOKENS_OUTPUT,
  LLM_TOKENS_REASONING,
  RETRIEVAL_ITEM_HASHES,
  RETRIEVAL_ITEM_IDS,
  RETRIEVAL_ITEM_METADATA,
  RETRIEVAL_ITEM_SCORES,
  TOOL_KIND,
} from "../generated.ts";
import type { CompatRow, Dialect, Transform } from "./types.ts";
import { when } from "./types.ts";

/**
 * openinference 0.1.46: content patterns reviewed against https://github.com/Arize-ai/openinference/blob/python-openinference-semantic-conventions-v0.1.46/spec/attributes/semantic-conventions.md
 *
 * 2026-11-21. Version is the openinference-semantic-conventions Python package (tag python-openinference-semantic-conventions-v0.1.46). Read every attribute of python/.../semconv/trace/__init__.py and of spec/attributes/semantic-conventions.md at that same tag (checked again against main, which adds only attributes outside content) and spec/attributes/conventions.md for the flattening rules (`<list>.<i>.<item namespace>.<leaf>`). Entries with `kind: filter` are user-defined JSON that can carry full text but also C1 keys: only an allow-list of keys survives. Left out on purpose: `annotation.metadata`, `llm.invocation_parameters`, `llm.tools.*` and `tool.*` (tool definitions, not content), `*.signature`, `session.id`, `user.id`, ids and counters.
 */
export const content: Dialect["content"] = [
  {
    pattern: "input.value",
    brief: "Input of any span, usually the user question or tool arguments.",
  },
  { pattern: "output.value", brief: "Output of any span." },
  {
    pattern: "input.documents.*.document.content",
    brief: "Text of a document passed to a span as input.",
  },
  {
    pattern: "input.documents.*.document.url",
    brief: "URL of an input file document; can be a base64 data URI.",
  },
  {
    pattern: "output.documents.*.document.content",
    brief: "Text of a document returned by a span.",
  },
  {
    pattern: "output.documents.*.document.url",
    brief: "URL of an output file document; can be a base64 data URI.",
  },
  {
    pattern: "input.images.*.image.url",
    brief: "Input image link or base64 data URI.",
  },
  {
    pattern: "output.images.*.image.url",
    brief: "Output image link or base64 data URI.",
  },
  {
    pattern: "llm.input_messages.*.message.content",
    brief: "Text of an input message.",
  },
  {
    pattern: "llm.input_messages.*.message.contents.*.message_content.text",
    brief: "Text part of an input message, visible reasoning included.",
  },
  {
    pattern: "llm.input_messages.*.message.contents.*.message_content.data",
    brief:
      "Opaque vendor data of an input message part (e.g. Anthropic redacted thinking).",
  },
  {
    pattern:
      "llm.input_messages.*.message.contents.*.message_content.encrypted_content",
    brief: "Encrypted reasoning content of an input message part (OpenAI).",
  },
  {
    pattern:
      "llm.input_messages.*.message.contents.*.message_content.image.image.url",
    brief: "Image part of an input message, link or base64 data URI.",
  },
  {
    pattern:
      "llm.input_messages.*.message.contents.*.message_content.audio.audio.url",
    brief: "Audio part of an input message, link or base64 data URI.",
  },
  {
    pattern:
      "llm.input_messages.*.message.contents.*.message_content.audio.audio.transcript",
    brief: "Transcript of an audio part of an input message.",
  },
  {
    pattern:
      "llm.input_messages.*.message.contents.*.message_content.video.video.url",
    brief: "Video part of an input message, link or base64 data URI.",
  },
  {
    pattern:
      "llm.input_messages.*.message.contents.*.message_content.document.document.content",
    brief: "Inline text document in an input message.",
  },
  {
    pattern:
      "llm.input_messages.*.message.contents.*.message_content.document.document.url",
    brief: "File document in an input message, link or base64 data URI.",
  },
  {
    pattern:
      "llm.input_messages.*.message.tool_calls.*.tool_call.function.arguments",
    brief: "Tool call arguments (JSON) of an input message.",
  },
  {
    pattern: "llm.input_messages.*.message.function_call_arguments_json",
    brief: "Deprecated function call arguments of an input message.",
  },
  {
    pattern: "llm.output_messages.*.message.content",
    brief: "Text of an output message.",
  },
  {
    pattern: "llm.output_messages.*.message.contents.*.message_content.text",
    brief: "Text part of an output message, visible reasoning included.",
  },
  {
    pattern: "llm.output_messages.*.message.contents.*.message_content.data",
    brief:
      "Opaque vendor data of an output message part (e.g. Anthropic redacted thinking).",
  },
  {
    pattern:
      "llm.output_messages.*.message.contents.*.message_content.encrypted_content",
    brief: "Encrypted reasoning content of an output message part (OpenAI).",
  },
  {
    pattern:
      "llm.output_messages.*.message.contents.*.message_content.image.image.url",
    brief: "Image part of an output message, link or base64 data URI.",
  },
  {
    pattern:
      "llm.output_messages.*.message.contents.*.message_content.audio.audio.url",
    brief: "Audio part of an output message, link or base64 data URI.",
  },
  {
    pattern:
      "llm.output_messages.*.message.contents.*.message_content.audio.audio.transcript",
    brief: "Transcript of an audio part of an output message.",
  },
  {
    pattern:
      "llm.output_messages.*.message.contents.*.message_content.video.video.url",
    brief: "Video part of an output message, link or base64 data URI.",
  },
  {
    pattern:
      "llm.output_messages.*.message.contents.*.message_content.document.document.content",
    brief: "Inline text document in an output message.",
  },
  {
    pattern:
      "llm.output_messages.*.message.contents.*.message_content.document.document.url",
    brief: "File document in an output message, link or base64 data URI.",
  },
  {
    pattern:
      "llm.output_messages.*.message.tool_calls.*.tool_call.function.arguments",
    brief: "Tool call arguments (JSON) of an output message.",
  },
  {
    pattern: "llm.output_messages.*.message.function_call_arguments_json",
    brief: "Deprecated function call arguments of an output message.",
  },
  {
    pattern: "llm.function_call",
    brief: "Deprecated function call object with its arguments.",
  },
  {
    pattern: "llm.prompts",
    brief:
      "Prompts of a completions API request; flattened (`.<i>.prompt.text`) or one string-array key.",
  },
  {
    pattern: "llm.choices",
    brief:
      "Choices returned by a completions API; flattened (`.<i>.completion.text`) or one string-array key.",
  },
  {
    pattern: "llm.prompt_template.template",
    brief: "Prompt template text; can embed literal content.",
  },
  {
    pattern: "llm.prompt_template.variables",
    brief: "Values applied to the prompt template (JSON).",
  },
  {
    pattern: "retrieval.documents.*.document.content",
    brief: "Text of a retrieved document.",
  },
  {
    pattern: "retrieval.documents.*.document.url",
    brief:
      "URL of a retrieved document; can be a base64 data URI of a whole file.",
  },
  { pattern: "reranker.query", brief: "Query text of a reranker." },
  {
    pattern: "reranker.input_documents.*.document.content",
    brief: "Text of a document given to a reranker.",
  },
  {
    pattern: "reranker.input_documents.*.document.url",
    brief:
      "URL of a document given to a reranker; can be a base64 data URI of a whole file.",
  },
  {
    pattern: "reranker.output_documents.*.document.content",
    brief: "Text of a document returned by a reranker.",
  },
  {
    pattern: "reranker.output_documents.*.document.url",
    brief:
      "URL of a document returned by a reranker; can be a base64 data URI of a whole file.",
  },
  {
    pattern: "embedding.embeddings.*.embedding.text",
    brief: "Text that was embedded.",
  },
  {
    pattern: "embedding.embeddings.*.embedding.vector",
    brief: "Embedding vector; it can be inverted to its text.",
  },
  {
    pattern: "annotations.*.annotation.explanation",
    brief:
      "Free-text reason of a span-scoped annotation; it can quote the content.",
  },
  {
    pattern: "evaluations.*.evaluation.explanation",
    brief:
      "Free-text reason of a span-scoped evaluation; it can quote the content.",
  },
  {
    pattern: "trace.annotations.*.annotation.explanation",
    brief:
      "Free-text reason of a trace-scoped annotation; it can quote the content.",
  },
  {
    pattern: "trace.evaluations.*.evaluation.explanation",
    brief:
      "Free-text reason of a trace-scoped evaluation; it can quote the content.",
  },
  {
    pattern: "session.annotations.*.annotation.explanation",
    brief:
      "Free-text reason of a session-scoped annotation; it can quote the content.",
  },
  {
    pattern: "session.evaluations.*.evaluation.explanation",
    brief:
      "Free-text reason of a session-scoped evaluation; it can quote the content.",
  },
  {
    pattern: "metadata",
    kind: "filter",
    brief: "Metadata of a span, user-defined JSON that can carry full text.",
  },
  {
    pattern: "input.documents.*.document.metadata",
    kind: "filter",
    brief: "Metadata of an input document.",
  },
  {
    pattern: "output.documents.*.document.metadata",
    kind: "filter",
    brief: "Metadata of an output document.",
  },
  {
    pattern: "retrieval.documents.*.document.metadata",
    kind: "filter",
    brief: "Metadata of a retrieved document.",
  },
  {
    pattern: "reranker.input_documents.*.document.metadata",
    kind: "filter",
    brief: "Metadata of a document given to a reranker.",
  },
  {
    pattern: "reranker.output_documents.*.document.metadata",
    kind: "filter",
    brief: "Metadata of a document returned by a reranker.",
  },
];

const KIND = "openinference.span.kind";
const toInt: Transform = { kind: "to_int" };
/** The ingest derives `ctxflow_core.hash.<content key>` (the plain text hash) before it drops a document text. */
const DERIVED_HASH = "ctxflow_core.hash.";

/** The documents of a RETRIEVER (`retrieval.documents.{i}`) or a RERANKER (`reranker.output_documents.{i}`), as item lists. */
function documents(kind: string, prefix: string): CompatRow[] {
  const at = [when.equals(KIND, kind)];
  return [
    {
      source: `${prefix}.{i}.document.id`,
      when: at,
      target: RETRIEVAL_ITEM_IDS,
    },
    {
      source: `${DERIVED_HASH}${prefix}.{i}.document.content`,
      when: at,
      target: RETRIEVAL_ITEM_HASHES,
    },
    {
      source: `${prefix}.{i}.document.score`,
      when: at,
      target: RETRIEVAL_ITEM_SCORES,
    },
    {
      source: `${prefix}.{i}.document.metadata`,
      when: at,
      target: RETRIEVAL_ITEM_METADATA,
      transform: { kind: "json_text" },
    },
  ];
}

/**
 * OpenInference span kinds: AGENT is an agent invocation; TOOL, RETRIEVER and RERANKER are tool calls; LLM is a
 * model call of unknown shape. CHAIN says nothing the product reads. A tool name is `tool.name` only (never the span
 * name). The runtime is the part of the scope name after `openinference.instrumentation.`.
 */
export const compat: Dialect["compat"] = [
  {
    source: KIND,
    target: AGENT_OPERATION,
    transform: { kind: "enum", values: { AGENT: "invoke" } },
  },
  {
    source: KIND,
    target: TOOL_KIND,
    transform: {
      kind: "enum",
      values: { TOOL: "tool", RETRIEVER: "retrieval", RERANKER: "rerank" },
    },
  },
  {
    source: "tool.name",
    when: [when.equals(KIND, "TOOL")],
    target: CTXFLOW_TOOL_NAME,
  },
  {
    source: KIND,
    target: LLM_OPERATION,
    transform: { kind: "enum", values: { LLM: "llm" } },
  },
  { source: "llm.model_name", target: LLM_MODEL },
  { source: "llm.provider", target: LLM_PROVIDER },
  { source: "llm.system", target: LLM_PROVIDER },
  {
    source: "llm.token_count.prompt",
    target: LLM_TOKENS_INPUT,
    transform: toInt,
  },
  {
    source: "llm.token_count.completion",
    target: LLM_TOKENS_OUTPUT,
    transform: toInt,
  },
  {
    source: "llm.token_count.prompt_details.cache_read",
    target: LLM_TOKENS_CACHE_READ,
    transform: toInt,
  },
  {
    source: "llm.token_count.prompt_details.cache_write",
    target: LLM_TOKENS_CACHE_WRITE,
    transform: toInt,
  },
  {
    source: "llm.token_count.completion_details.reasoning",
    target: LLM_TOKENS_REASONING,
    transform: toInt,
  },
  ...documents("RETRIEVER", "retrieval.documents"),
  ...documents("RERANKER", "reranker.output_documents"),
  {
    source: "scope.name",
    from: "scope",
    when: [when.present(KIND)],
    target: AGENT_BACKEND,
    transform: {
      kind: "strip_prefix",
      prefix: "openinference.instrumentation.",
    },
  },
];

export const openinference: Dialect = {
  name: "openinference",
  version: "0.1.46",
  spec: "https://github.com/Arize-ai/openinference/blob/python-openinference-semantic-conventions-v0.1.46/spec/attributes/semantic-conventions.md",
  content,
  compat,
};
