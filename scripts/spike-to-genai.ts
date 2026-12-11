/**
 * Rewrites the OTLP/JSON spike fixtures (`tests/fixtures/spike/<name>.otlp.json.gz`) so that they
 * use standard OpenTelemetry GenAI keys, which the core maps with its compatibility table
 * (`server/semconv/dialects`). Deterministic and idempotent. Usage:
 *
 *   node scripts/spike-to-genai.ts
 *
 * Mapping, by span name:
 * - `agent.turn`: `gen_ai.operation.name=invoke_agent`, `gen_ai.agent.name` = the `service.name` of
 *   the resource (the spike has no other agent identity).
 * - `agent.tool_call` (a remote MCP client call): span kind CLIENT, `mcp.method.name=tools/call`,
 *   `gen_ai.tool.name` from `tool.name`. The spike has no pair id, so no `mcp.session.id`.
 * - `mcp.tool <name>`: `mcp.method.name=tools/call`, `gen_ai.tool.name` from `tool.name`.
 * - `ingest.<op>`: `ctxflow.ingest.operation=<op>` (OpenTelemetry has no ingestion convention).
 * - Retrieval spans (OpenInference), conversation (`session.id`, `gen_ai.conversation.id`), user
 *   (`user.id`) and tokens (`gen_ai.usage.*`) are already standard and stay.
 * - The private spike keys `ctxflow.turn`, `ctxflow.action.*`, `ctxflow.usage.*` and `tool.name` are
 *   removed. `ctxflow.tool.status`, `ctxflow.data.*`, `ctxflow.agent.*` and the ingest keys stay:
 *   the core reads them.
 * The observer fixtures (`*.observe.otlp.json.gz`) are retired (ADR-013) and not touched here.
 */
import { readFileSync, writeFileSync } from "node:fs";
import { gunzipSync, gzipSync } from "node:zlib";
import { z } from "zod";

const keyValue = z.object({
  key: z.string(),
  value: z.record(z.string(), z.unknown()),
});
type KeyValue = z.infer<typeof keyValue>;
const span = z
  .object({
    name: z.string(),
    kind: z.number().optional(),
    attributes: z.array(keyValue),
  })
  .passthrough();
type Span = z.infer<typeof span>;
const request = z
  .object({
    resourceSpans: z.array(
      z
        .object({
          resource: z.object({ attributes: z.array(keyValue) }).passthrough(),
          scopeSpans: z.array(z.object({ spans: z.array(span) }).passthrough()),
        })
        .passthrough(),
    ),
  })
  .passthrough();
type Request = z.infer<typeof request>;

const NAMES = ["ctxobs", "ctxobs_sql", "ctxobs_unst"];
const REMOVED = [
  /^ctxflow\.turn$/,
  /^ctxflow\.action\./,
  /^ctxflow\.usage\./,
  /^tool\.name$/,
];

const str = (key: string, value: string): KeyValue => ({
  key,
  value: { stringValue: value },
});

function stringOf(attrs: KeyValue[], key: string): string | undefined {
  const v = attrs.find((a) => a.key === key)?.value["stringValue"];
  return typeof v === "string" ? v : undefined;
}

/** The standard keys a span gets, by its (spike) name. */
function added(span: Span, service: string | undefined): KeyValue[] {
  const tool =
    stringOf(span.attributes, "tool.name") ??
    stringOf(span.attributes, "gen_ai.tool.name");
  if (span.name === "agent.turn") {
    return [
      str("gen_ai.operation.name", "invoke_agent"),
      ...(service === undefined ? [] : [str("gen_ai.agent.name", service)]),
    ];
  }
  if (span.name === "agent.tool_call") {
    return [
      str("mcp.method.name", "tools/call"),
      ...(tool === undefined ? [] : [str("gen_ai.tool.name", tool)]),
    ];
  }
  if (span.name.startsWith("mcp.tool")) {
    const name = tool ?? span.name.slice("mcp.tool ".length);
    return [
      str("mcp.method.name", "tools/call"),
      str("gen_ai.tool.name", name),
    ];
  }
  if (span.name.startsWith("ingest.")) {
    return [str("ctxflow.ingest.operation", span.name.slice("ingest.".length))];
  }
  return [];
}

function translate(requests: Request[]): Request[] {
  for (const request of requests) {
    for (const rs of request.resourceSpans) {
      const service = stringOf(rs.resource.attributes, "service.name");
      for (const ss of rs.scopeSpans) {
        for (const span of ss.spans) {
          if (span.name === "agent.tool_call") {
            span.kind = 3;
            span.attributes = span.attributes.filter(
              (a) => a.key !== "gen_ai.operation.name",
            );
          }
          const have = new Set(span.attributes.map((a) => a.key));
          const extra = added(span, service).filter((a) => !have.has(a.key));
          span.attributes = [
            ...span.attributes.filter(
              (a) => !REMOVED.some((re) => re.test(a.key)),
            ),
            ...extra,
          ];
        }
      }
    }
  }
  return requests;
}

for (const name of NAMES) {
  const url = new URL(
    `../tests/fixtures/spike/${name}.otlp.json.gz`,
    import.meta.url,
  );
  const requests = z
    .array(request)
    .parse(JSON.parse(gunzipSync(readFileSync(url)).toString("utf8")));
  writeFileSync(
    url,
    gzipSync(JSON.stringify(translate(requests)), { level: 9 }),
  );
}
