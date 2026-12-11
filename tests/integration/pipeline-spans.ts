/** OTLP/JSON builders of the pipeline spans (`ingest.*`, `data.write`) and of the reads that consume them. */

export type Attr = string | number | boolean;

/** An OTLP/JSON attribute: a scalar, a list of strings or a list of integers. */
export type KeyValue =
  | ReturnType<typeof attribute>
  | ReturnType<typeof stringList>
  | ReturnType<typeof intList>
  | ReturnType<typeof doubleList>;

export function attribute(key: string, value: Attr) {
  if (typeof value === "string") return { key, value: { stringValue: value } };
  if (typeof value === "boolean") return { key, value: { boolValue: value } };
  return Number.isInteger(value)
    ? { key, value: { intValue: String(value) } }
    : { key, value: { doubleValue: value } };
}

/** An OTLP string-array attribute. */
export function stringList(key: string, values: string[]) {
  return {
    key,
    value: {
      arrayValue: { values: values.map((stringValue) => ({ stringValue })) },
    },
  };
}

/** An OTLP int-array attribute (the integers travel as decimal text). */
export function intList(key: string, values: number[]) {
  return {
    key,
    value: {
      arrayValue: { values: values.map((n) => ({ intValue: String(n) })) },
    },
  };
}

/** An OTLP double-array attribute (to write a value an integer list must refuse). */
export function doubleList(key: string, values: number[]) {
  return {
    key,
    value: {
      arrayValue: { values: values.map((doubleValue) => ({ doubleValue })) },
    },
  };
}

/** Wall clock of the scenarios: `nano("08:10:05")` is 2027-01-15T08:10:05Z. */
const DAY = "2027-01-15";
export const nano = (time: string, plusMs = 0, plusMicros = 0) =>
  String(
    // A full ISO date-time keeps its own date; a bare time is on `DAY`.
    BigInt(Date.parse(time.includes("T") ? time : `${DAY}T${time}Z`) + plusMs) *
      1_000_000n +
      BigInt(plusMicros) * 1_000n,
  );

/** Trace id of the label `n`: the same label is the same trace in every call. */
export const traceOf = (n: number) => n.toString(16).padStart(32, "a");
/** Span id of the label `n`. */
export const spanOf = (n: number) => n.toString(16).padStart(16, "b");

/** What an `ingest.*` or `data.write` span declares. */
export interface PipelineSpan {
  name:
    | "ingest.parse"
    | "ingest.chunk"
    | "ingest.embed"
    | "ingest.upsert"
    | "ingest.delete"
    | "data.write";
  /** `service.name` of the writer: the index and source name. */
  service: string;
  /** Labels of the trace and of the span (`traceOf`, `spanOf`). */
  trace: number;
  span: number;
  /** End of the span (`HH:MM:SS`); it starts one second before. */
  at: string;
  /** Microseconds added to the end (and the start) of the span. */
  atMicros?: number;
  failed?: boolean;
  sourceId?: string;
  sourceVersion?: string;
  sourceHash?: string;
  /** Chunk ids and the text hash of each, same order. */
  ids?: string[];
  hashes?: string[];
  /** `data.write`: the source and the records it wrote, with their versions. */
  record?: { source: string; ids: string[]; versions: string[] };
}

/** One OTLP request with `spans`, grouped by service. */
export function pipelineBody(...spans: PipelineSpan[]) {
  const services = [...new Set(spans.map((s) => s.service))];
  return {
    resourceSpans: services.map((service) => ({
      resource: { attributes: [attribute("service.name", service)] },
      scopeSpans: [
        {
          scope: { name: "ctxflow-otel" },
          spans: spans
            .filter((s) => s.service === service)
            .map((s) => ({
              traceId: traceOf(s.trace),
              spanId: spanOf(s.span),
              parentSpanId: "",
              name: s.name,
              kind: 1,
              startTimeUnixNano: nano(s.at, -1000, s.atMicros),
              endTimeUnixNano: nano(s.at, 0, s.atMicros),
              attributes: [
                ...(s.name.startsWith("ingest.")
                  ? [
                      attribute(
                        "ctxflow.ingest.operation",
                        s.name.slice("ingest.".length),
                      ),
                    ]
                  : []),
                ...(s.sourceId === undefined
                  ? []
                  : [attribute("ctxflow.source_id", s.sourceId)]),
                ...(s.sourceVersion === undefined
                  ? []
                  : [attribute("ctxflow.source_version", s.sourceVersion)]),
                ...(s.sourceHash === undefined
                  ? []
                  : [attribute("ctxflow.source_hash", s.sourceHash)]),
                ...(s.ids === undefined
                  ? []
                  : [stringList("ctxflow.chunks.ids", s.ids)]),
                ...(s.hashes === undefined
                  ? []
                  : [stringList("ctxflow.chunks.text_hashes", s.hashes)]),
                ...(s.record === undefined
                  ? []
                  : [
                      attribute("ctxflow.data.operation", "write"),
                      attribute("ctxflow.data.source", s.record.source),
                      stringList("ctxflow.data.record_ids", s.record.ids),
                      stringList(
                        "ctxflow.data.record_versions",
                        s.record.versions,
                      ),
                    ]),
              ],
              status: { code: s.failed === true ? 2 : 0 },
            })),
        },
      ],
    })),
  };
}

/** One turn whose retrieval tool call returned chunks by id and text hash (`""`: not declared). */
export function chunkReadBody(
  label: string,
  at: string,
  ids: string[],
  hashes: string[],
) {
  const span = (
    id: string,
    name: string,
    from: number,
    to: number,
    attrs: KeyValue[],
    parent = "",
  ) => ({
    traceId: `9${label.padStart(31, "0")}`,
    spanId: id,
    parentSpanId: parent,
    name,
    kind: 1,
    startTimeUnixNano: nano(at, from),
    endTimeUnixNano: nano(at, to),
    attributes: attrs,
    status: { code: 0 },
  });
  const identity = [
    attribute("session.id", `s-${label}`),
    attribute("user.id", "golden-user"),
  ];
  return {
    resourceSpans: [
      {
        resource: { attributes: [attribute("service.name", "chunks-agent")] },
        scopeSpans: [
          {
            scope: { name: "ctxflow-otel" },
            spans: [
              span(`a${label.padStart(15, "0")}`, "agent.turn", -1000, 3000, [
                ...identity,
                attribute("ctxflow.agent.operation", "invoke"),
              ]),
              span(
                `b${label.padStart(15, "0")}`,
                "agent.tool_call",
                0,
                2000,
                [
                  ...identity,
                  attribute("ctxflow.tool.name", "search"),
                  attribute("ctxflow.tool.kind", "retrieval"),
                  attribute("ctxflow.tool.status", "OK"),
                  stringList("ctxflow.retrieval.item_ids", ids),
                  stringList("ctxflow.retrieval.item_hashes", hashes),
                ],
                `a${label.padStart(15, "0")}`,
              ),
            ],
          },
        ],
      },
    ],
  };
}

/** An OTLP/JSON span. */
export interface OtlpSpan {
  traceId: string;
  spanId: string;
  parentSpanId: string;
  name: string;
  kind: number;
  startTimeUnixNano: string;
  endTimeUnixNano: string;
  attributes: KeyValue[];
  status: { code: number };
}

/** What a span needs: labels of the trace, span and parent (`traceOf`, `spanOf`), and ms offsets from `at`. */
export interface SpanOptions {
  name: string;
  trace: number;
  span: number;
  /** Label of the parent span; none: a root. */
  parent?: number;
  /** Wall clock the offsets count from (`HH:MM:SS`). */
  at?: string;
  /** Start and end, in ms after `at`. */
  from?: number;
  to?: number;
  kind?: number;
  failed?: boolean;
  attributes?: KeyValue[];
}

/** One span with explicit labels and times: the base of the step, agent, LLM and HTTP spans of the tests. */
export function otlpSpan(o: SpanOptions): OtlpSpan {
  const at = o.at ?? "09:00:00";
  return {
    traceId: traceOf(o.trace),
    spanId: spanOf(o.span),
    parentSpanId: o.parent === undefined ? "" : spanOf(o.parent),
    name: o.name,
    kind: o.kind ?? 1,
    startTimeUnixNano: nano(at, o.from ?? 0),
    endTimeUnixNano: nano(at, o.to ?? 1000),
    attributes: o.attributes ?? [],
    status: { code: o.failed === true ? 2 : 0 },
  };
}

/** An artifact a step names: a declared one `{kind, id, hash}`, a plain value (`kind` absent), or a plain value known by its sha256. */
export interface StepArtifact {
  id: string;
  kind?: string;
  hash?: string;
  /** Default: `declared` with a kind, `value` without one. */
  basis?: "declared" | "value" | "value_hash";
}

export interface StepOptions extends Omit<SpanOptions, "name" | "attributes"> {
  /** Step name (`ctxflow.step.name`); the span is named `step <name>`. */
  name: string;
  inputs?: StepArtifact[];
  outputs?: StepArtifact[];
  /** Per output, the indexes of the inputs it derives from; absent or `[]`: every input. */
  derived?: number[][];
  attempt?: number;
  truncated?: boolean;
  pipeline?: { id: string; name?: string; parent?: string };
  /** Attributes added as they are (to write a malformed list). */
  extra?: KeyValue[];
}

/** The lists of one side, with the omission rules of 7-2a: kinds and hashes left out when all empty, basis always. */
function sideLists(
  side: "input" | "output",
  items: StepArtifact[],
): KeyValue[] {
  if (items.length === 0) return [];
  const key = (suffix: string) => `ctxflow.step.${side}_${suffix}`;
  const kinds = items.map((i) => i.kind ?? "");
  const hashes = items.map((i) => i.hash ?? "");
  return [
    stringList(
      key("ids"),
      items.map((i) => i.id),
    ),
    ...(kinds.every((k) => k === "") ? [] : [stringList(key("kinds"), kinds)]),
    ...(hashes.every((h) => h === "")
      ? []
      : [stringList(key("hashes"), hashes)]),
    stringList(
      key("basis"),
      items.map(
        (i) => i.basis ?? (i.kind === undefined ? "value" : "declared"),
      ),
    ),
  ];
}

/** A `step {name}` span as the 7-2a SDK writes it (inputs, outputs, derivation, attempt, pipeline keys). */
export function stepSpan(o: StepOptions): OtlpSpan {
  const derived = o.derived ?? [];
  const counts = (o.outputs ?? []).map((_, i) => derived[i]?.length ?? 0);
  return otlpSpan({
    ...o,
    name: `step ${o.name}`,
    attributes: [
      ...(o.pipeline === undefined
        ? []
        : [
            attribute("ctxflow.pipeline.id", o.pipeline.id),
            ...(o.pipeline.name === undefined
              ? []
              : [attribute("ctxflow.pipeline.name", o.pipeline.name)]),
            ...(o.pipeline.parent === undefined
              ? []
              : [attribute("ctxflow.pipeline.parent_id", o.pipeline.parent)]),
          ]),
      attribute("ctxflow.step.name", o.name),
      ...(o.attempt === undefined
        ? []
        : [attribute("ctxflow.step.attempt", o.attempt)]),
      ...sideLists("input", o.inputs ?? []),
      ...sideLists("output", o.outputs ?? []),
      ...(counts.every((c) => c === 0)
        ? []
        : [
            intList("ctxflow.step.output_derived_counts", counts),
            intList("ctxflow.step.output_derived_from", derived.flat()),
          ]),
      ...(o.truncated === true
        ? [attribute("ctxflow.step.truncated", true)]
        : []),
      ...(o.extra ?? []),
    ],
  });
}

/** One OTLP request with these spans under one resource (`service.name`). */
export function requestBody(service: string, ...spans: OtlpSpan[]) {
  return {
    resourceSpans: [
      {
        resource: { attributes: [attribute("service.name", service)] },
        scopeSpans: [{ scope: { name: "ctxflow-otel" }, spans }],
      },
    ],
  };
}

/** `invoke_agent <name>` (GenAI): an agent turn as the SDK writes it. */
export const agentSpan = (o: Omit<SpanOptions, "name"> & { agent: string }) =>
  otlpSpan({
    ...o,
    name: `invoke_agent ${o.agent}`,
    attributes: [
      attribute("gen_ai.operation.name", "invoke_agent"),
      attribute("gen_ai.agent.name", o.agent),
      ...(o.attributes ?? []),
    ],
  });

/** An LLM call (OpenInference `LLM`) with its token usage. */
export const llmSpan = (
  o: Omit<SpanOptions, "name"> & { tokensIn?: number; tokensOut?: number },
) =>
  otlpSpan({
    ...o,
    name: "generate",
    attributes: [
      attribute("openinference.span.kind", "LLM"),
      attribute("llm.model_name", "test-model"),
      ...(o.tokensIn === undefined
        ? []
        : [attribute("llm.token_count.prompt", o.tokensIn)]),
      ...(o.tokensOut === undefined
        ? []
        : [attribute("llm.token_count.completion", o.tokensOut)]),
      ...(o.attributes ?? []),
    ],
  });

/** An OpenInference `CHAIN` span, with the token usage it may carry (a turn of another dialect). */
export const chainSpan = (
  o: Omit<SpanOptions, "name"> & { tokensIn?: number; tokensOut?: number },
) =>
  otlpSpan({
    ...o,
    name: "chain",
    attributes: [
      attribute("openinference.span.kind", "CHAIN"),
      ...(o.tokensIn === undefined
        ? []
        : [attribute("llm.token_count.prompt", o.tokensIn)]),
      ...(o.tokensOut === undefined
        ? []
        : [attribute("llm.token_count.completion", o.tokensOut)]),
      ...(o.attributes ?? []),
    ],
  });

/** A `data.write` span (a step) that wrote one record. */
export const dataWriteSpan = (o: Omit<SpanOptions, "name">) =>
  otlpSpan({
    ...o,
    name: "data.write",
    attributes: [
      attribute("ctxflow.data.source", "crm"),
      stringList("ctxflow.data.record_ids", ["r-1"]),
      stringList("ctxflow.data.record_versions", ["v1"]),
      ...(o.attributes ?? []),
    ],
  });

/** A tool call of an agent (`agent.tool_call`); with `items` it returned those chunks by id (`hashes`: their text hashes). */
export const toolSpan = (
  o: Omit<SpanOptions, "name"> & {
    tool: string;
    items?: { ids: string[]; hashes: string[] };
  },
) =>
  otlpSpan({
    ...o,
    name: "agent.tool_call",
    attributes: [
      attribute("ctxflow.tool.name", o.tool),
      attribute(
        "ctxflow.tool.kind",
        o.items === undefined ? "tool" : "retrieval",
      ),
      attribute("ctxflow.tool.status", "OK"),
      ...(o.items === undefined
        ? []
        : [
            stringList("ctxflow.retrieval.item_ids", o.items.ids),
            stringList("ctxflow.retrieval.item_hashes", o.items.hashes),
          ]),
      ...(o.attributes ?? []),
    ],
  });

/** An HTTP client call. */
export const httpSpan = (o: Omit<SpanOptions, "name"> & { url?: string }) =>
  otlpSpan({
    ...o,
    name: "GET",
    kind: 3,
    attributes: [
      attribute("http.request.method", "GET"),
      attribute("server.address", "api.example.test"),
      attribute("url.template", o.url ?? "/v1/items"),
      attribute("http.response.status_code", 200),
      ...(o.attributes ?? []),
    ],
  });

/**
 * The spans of a trace with two steps and agents inside them (7-2b UC12, UC14): `extract` holds two
 * sibling agents, each with a tool and an LLM call (the first tool returns two chunks and has an
 * HTTP call under it), and an HTTP call outside the agents; `answer` holds one agent with a tool
 * that returns a chunk. `withKeys: false` gives the same tree with no step or pipeline key.
 * Span labels: `extract` 1, agents 2, 6 and 11, tools 3, 7 and 12, LLM calls 5 and 8, HTTP 4 and 9,
 * `answer` 10.
 */
export function agentsInSteps(trace: number, withKeys: boolean): OtlpSpan[] {
  const conversation = attribute("gen_ai.conversation.id", `conv-${trace}`);
  const step = (
    name: string,
    span: number,
    from: number,
    to: number,
  ): OtlpSpan =>
    withKeys
      ? stepSpan({
          name,
          trace,
          span,
          from,
          to,
          pipeline: { id: `p-${trace}`, name: "agents" },
        })
      : otlpSpan({ name: `step ${name}`, trace, span, from, to });
  return [
    step("extract", 1, 0, 4000),
    agentSpan({
      agent: "researcher",
      trace,
      span: 2,
      parent: 1,
      from: 100,
      to: 1500,
      attributes: [conversation],
    }),
    toolSpan({
      tool: "search",
      trace,
      span: 3,
      parent: 2,
      from: 200,
      to: 900,
      items: { ids: ["c-1", "c-2"], hashes: ["a".repeat(64), "b".repeat(64)] },
    }),
    httpSpan({ trace, span: 4, parent: 3, from: 300, to: 400 }),
    llmSpan({
      trace,
      span: 5,
      parent: 2,
      from: 1000,
      to: 1400,
      tokensIn: 10,
      tokensOut: 20,
    }),
    agentSpan({
      agent: "writer",
      trace,
      span: 6,
      parent: 1,
      from: 1600,
      to: 3000,
      attributes: [conversation],
    }),
    toolSpan({
      tool: "lookup",
      trace,
      span: 7,
      parent: 6,
      from: 1700,
      to: 2000,
    }),
    llmSpan({
      trace,
      span: 8,
      parent: 6,
      from: 2100,
      to: 2900,
      tokensIn: 3,
      tokensOut: 4,
    }),
    httpSpan({ trace, span: 9, parent: 1, from: 3200, to: 3300 }),
    step("answer", 10, 4100, 6000),
    agentSpan({
      agent: "checker",
      trace,
      span: 11,
      parent: 10,
      from: 4200,
      to: 5800,
      attributes: [conversation],
    }),
    toolSpan({
      tool: "search",
      trace,
      span: 12,
      parent: 11,
      from: 4300,
      to: 4800,
      items: { ids: ["c-3"], hashes: ["c".repeat(64)] },
    }),
  ];
}
