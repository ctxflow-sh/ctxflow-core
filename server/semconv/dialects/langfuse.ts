import {
  AGENT_NAME,
  AGENT_OPERATION,
  CTXFLOW_TOOL_NAME,
  CONVERSATION_ID,
  END_USER_ID,
  LLM_MODEL,
  LLM_OPERATION,
  LLM_TOKENS_INPUT,
  LLM_TOKENS_OUTPUT,
  TOOL_KIND,
} from "../generated.ts";
import type { Dialect } from "./types.ts";
import { when } from "./types.ts";

/**
 * langfuse 5.3.0 (Python SDK), 6.2.0 (@langfuse/core): content patterns reviewed against the attribute classes of the Langfuse SDKs (langfuse/_client/attributes.py, @langfuse/core LangfuseOtelSpanAttributes)
 *
 * 2026-12-08. Read the attribute constants and the helpers that build the values in the Python SDK 5.3.0 and in @langfuse/core 6.2.0. All the keys below are written as JSON text. Metadata is flattened one key per attribute (`langfuse.observation.metadata.<key>`), each value JSON-encoded, so it is `drop`, not `filter`: a `filter` entry accepts only a JSON object and would refuse a flattened value. Left out on purpose: names, ids, levels, flags and counters (`langfuse.trace.name`, `langfuse.trace.tags`, `langfuse.trace.public`, `langfuse.observation.type`, `langfuse.observation.level`, `langfuse.observation.prompt.name`, `langfuse.observation.prompt.version`, `langfuse.observation.usage_details`, `langfuse.observation.cost_details`, `langfuse.observation.completion_start_time`, `langfuse.environment`, `langfuse.release`, `langfuse.version`, `langfuse.internal.*`, `langfuse.experiment.id`, `langfuse.experiment.name`, `langfuse.experiment.dataset.id`, `langfuse.experiment.item.id`, `langfuse.experiment.item.version`, `langfuse.experiment.item.root_observation_id`, `langfuse.observation.skills_available`).
 */
const content: Dialect["content"] = [
  {
    pattern: "langfuse.observation.input",
    brief: "Input of an observation (JSON or text).",
  },
  {
    pattern: "langfuse.observation.output",
    brief: "Output of an observation (JSON or text).",
  },
  {
    pattern: "langfuse.observation.metadata",
    brief:
      "Observation metadata: the whole object, or one flattened `.<key>` entry, each a JSON text of any value.",
  },
  {
    pattern: "langfuse.observation.model.parameters",
    brief:
      "Model parameters of a generation (JSON); can hold stop sequences or response formats with literal text.",
  },
  {
    pattern: "langfuse.observation.status_message",
    brief:
      "Free-text status message of an observation; it can quote the content.",
  },
  { pattern: "langfuse.trace.input", brief: "Input of the trace (JS SDK)." },
  { pattern: "langfuse.trace.output", brief: "Output of the trace (JS SDK)." },
  {
    pattern: "langfuse.trace.metadata",
    brief:
      "Trace metadata: the whole object, or one flattened `.<key>` entry, each a JSON text of any value.",
  },
  {
    pattern: "langfuse.experiment.item.expected_output",
    brief: "Expected output of an experiment item.",
  },
  {
    pattern: "langfuse.experiment.item.metadata",
    brief: "Metadata of an experiment item (JSON).",
  },
  {
    pattern: "langfuse.experiment.metadata",
    brief: "Metadata of an experiment (JSON).",
  },
  {
    pattern: "langfuse.experiment.description",
    brief: "Free-text description of an experiment.",
  },
];

/**
 * Langfuse (SDK 5.x, JS SDK 6.x). `langfuse.observation.type` is `span`, `agent`, `tool`, `chain`, `retriever`,
 * `evaluator`, `guardrail`, `generation`, `embedding` or `event`: an agent is an agent invocation, a tool or a
 * retriever a tool call (the name of a tool or an agent is the span name), a generation a model call of unknown shape. The model is `langfuse.observation.model.name`
 * and the usage is a JSON object (`input`, `output`) in `langfuse.observation.usage_details`. The session and user of a
 * trace are the OTel `session.id` and `user.id` (read by the otel-core rows); the JS SDK also writes `langfuse.session.id`
 * and `langfuse.user.id`.
 */
const compat: Dialect["compat"] = [
  { source: "langfuse.session.id", target: CONVERSATION_ID },
  { source: "langfuse.user.id", target: END_USER_ID },
  {
    source: "langfuse.observation.type",
    target: AGENT_OPERATION,
    transform: { kind: "enum", values: { agent: "invoke" } },
  },
  {
    source: "langfuse.observation.type",
    target: TOOL_KIND,
    transform: {
      kind: "enum",
      values: { tool: "tool", retriever: "retrieval" },
    },
  },
  // The SDK writes the name of a tool or an agent only as the span name.
  {
    source: "span.name",
    from: "name",
    when: [when.equals("langfuse.observation.type", "tool")],
    target: CTXFLOW_TOOL_NAME,
  },
  {
    source: "span.name",
    from: "name",
    when: [when.equals("langfuse.observation.type", "agent")],
    target: AGENT_NAME,
  },
  {
    source: "langfuse.observation.type",
    target: LLM_OPERATION,
    transform: { kind: "enum", values: { generation: "llm" } },
  },
  { source: "langfuse.observation.model.name", target: LLM_MODEL },
  {
    source: "langfuse.observation.usage_details",
    target: LLM_TOKENS_INPUT,
    transform: { kind: "json_int", field: "input" },
  },
  {
    source: "langfuse.observation.usage_details",
    target: LLM_TOKENS_INPUT,
    transform: { kind: "json_int", field: "prompt_tokens" },
  },
  {
    source: "langfuse.observation.usage_details",
    target: LLM_TOKENS_INPUT,
    transform: { kind: "json_int", field: "input_tokens" },
  },
  {
    source: "langfuse.observation.usage_details",
    target: LLM_TOKENS_OUTPUT,
    transform: { kind: "json_int", field: "output" },
  },
  {
    source: "langfuse.observation.usage_details",
    target: LLM_TOKENS_OUTPUT,
    transform: { kind: "json_int", field: "completion_tokens" },
  },
  {
    source: "langfuse.observation.usage_details",
    target: LLM_TOKENS_OUTPUT,
    transform: { kind: "json_int", field: "output_tokens" },
  },
];

export const langfuse: Dialect = {
  name: "langfuse",
  version: "5.3.0 (Python SDK), 6.2.0 (@langfuse/core)",
  spec: "the attribute classes of the Langfuse SDKs (langfuse/_client/attributes.py, @langfuse/core LangfuseOtelSpanAttributes)",
  content,
  compat,
};
