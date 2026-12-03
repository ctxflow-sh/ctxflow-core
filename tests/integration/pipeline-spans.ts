/** OTLP/JSON builders of the pipeline spans (`ingest.*`, `data.write`) and of the reads that consume them. */

export type Attr = string | number | boolean;

/** An OTLP/JSON attribute: a scalar or a list of strings. */
export type KeyValue =
  ReturnType<typeof attribute> | ReturnType<typeof stringList>;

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

/** Wall clock of the scenarios: `nano("08:10:05")` is 2027-01-15T08:10:05Z. */
const DAY = "2027-01-15";
export const nano = (time: string, plusMs = 0) =>
  String(BigInt(Date.parse(`${DAY}T${time}Z`) + plusMs) * 1_000_000n);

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
              startTimeUnixNano: nano(s.at, -1000),
              endTimeUnixNano: nano(s.at),
              attributes: [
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
              ]),
              span(
                `b${label.padStart(15, "0")}`,
                "agent.tool_call",
                0,
                2000,
                [
                  ...identity,
                  attribute("tool.name", "search"),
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
