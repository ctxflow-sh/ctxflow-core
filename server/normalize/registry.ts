import {
  AGENT_TOOL_CALL_SPAN,
  AGENT_TURN_SPAN,
  DATA_WRITE_SPAN,
  INDEX_CHANGE_SPAN,
  INGEST_CHUNK_SPAN,
  INGEST_DELETE_SPAN,
  INGEST_DOCUMENT_SPAN,
  INGEST_EMBED_SPAN,
  INGEST_PARSE_SPAN,
  INGEST_RUN_SPAN,
  INGEST_UPSERT_SPAN,
  MCP_TOOL_SPAN_FMT,
  RETRIEVAL_SPAN,
  SOURCE_VERSION_SPAN,
  USAGE_SPAN_NAME,
} from "../semconv/generated";
import type { Adapter, AdapterInput, DialectId } from "../trace/types";
import { DERIVED_URL_SOURCE_KEY } from "../trace/values";

/** A dialect found in a span and the version of its convention, when the producer declares one. */
interface Detection {
  dialect: DialectId;
  conventionVersion: string | null;
}

/** Prefix of the MCP server tool span name (`mcp.tool {name}`). */
export const MCP_TOOL_SPAN_PREFIX = MCP_TOOL_SPAN_FMT.replace("{name}", "");

/** OTel MCP semconv attribute that marks an MCP span; the span may carry no `gen_ai.*` key (Python SDK client side). */
const MCP_METHOD_NAME = "mcp.method.name";

/**
 * Keys of an HTTP or database client call (OTel stable names, then the old ones): they route a span
 * to `otel-client`, which decides by span kind and keys whether it is a call.
 */
const CLIENT_CALL_KEYS: ReadonlySet<string> = new Set([
  "http.request.method",
  "http.method",
  "http.response.status_code",
  "http.status_code",
  "url.template",
  "url.path",
  "url.scheme",
  DERIVED_URL_SOURCE_KEY,
  "db.system.name",
  "db.system",
  "db.operation.name",
  "db.operation",
  "db.collection.name",
  "db.sql.table",
  "db.query.summary",
]);

/** Dialect that owns a schema URL, by host: its version only means something for that dialect. */
function schemaUrlDialect(url: URL): DialectId | null {
  const host = url.hostname.toLowerCase();
  if (host === "opentelemetry.io" && url.pathname.startsWith("/schemas/")) {
    return "otel-genai";
  }
  return null;
}

/**
 * Version of the convention of `dialect` from a schema URL (`.../schemas/1.37.0`) of the scope or
 * the resource, only from a URL whose host belongs to that dialect; null otherwise (ctxflow declares no
 * schema URL yet, so its version is always unknown).
 */
function conventionVersion(
  input: AdapterInput,
  dialect: DialectId,
): string | null {
  for (const text of [input.scope.schemaUrl, input.resource.schemaUrl]) {
    let url: URL;
    try {
      url = new URL(text);
    } catch {
      continue;
    }
    if (schemaUrlDialect(url) !== dialect) continue;
    const found = /\/(\d+\.\d+\.\d+)\/?$/.exec(url.pathname);
    if (found?.[1] !== undefined) return found[1];
  }
  return null;
}

const INGEST_SPANS: ReadonlySet<string> = new Set([
  INGEST_RUN_SPAN,
  INGEST_DOCUMENT_SPAN,
  INGEST_PARSE_SPAN,
  INGEST_CHUNK_SPAN,
  INGEST_EMBED_SPAN,
  INGEST_UPSERT_SPAN,
  INGEST_DELETE_SPAN,
]);

/**
 * Span names of the edge registry (`spans.yaml`) that mark a ctxflow span even without a
 * `ctxflow.*` attribute. The manual `retrieval` span counts only with document keys.
 */
function isCtxflowSpan(name: string, hasDocuments: boolean): boolean {
  return (
    name === AGENT_TURN_SPAN ||
    name === AGENT_TOOL_CALL_SPAN ||
    name === USAGE_SPAN_NAME ||
    name === DATA_WRITE_SPAN ||
    name === INDEX_CHANGE_SPAN ||
    name === SOURCE_VERSION_SPAN ||
    name.startsWith(MCP_TOOL_SPAN_PREFIX) ||
    INGEST_SPANS.has(name) ||
    (name === RETRIEVAL_SPAN && hasDocuments)
  );
}

/**
 * Dialects present in a span, by its attribute names and its span name (ctxflow). A span can
 * match more than one (two instrumentations writing on the same span); every match is reported
 * and the `dedup` stage unites what they say.
 */
function detectDialects(input: AdapterInput): Detection[] {
  const found = new Set<DialectId>();
  let hasDocuments = false;
  for (const key of input.spanAttributes.keys()) {
    if (key === "openinference.span.kind") found.add("openinference");
    else if (key.startsWith("gen_ai.")) found.add("otel-genai");
    else if (key === MCP_METHOD_NAME) {
      // Also a call of `otel-client` (every method but `tools/call`, which is a tool call).
      found.add("otel-genai");
      found.add("otel-client");
    } else if (CLIENT_CALL_KEYS.has(key)) found.add("otel-client");
    else if (key.startsWith("ctxflow.")) found.add("ctxflow");
    else if (key.startsWith("retrieval.documents.")) hasDocuments = true;
  }
  if (isCtxflowSpan(input.span.name, hasDocuments)) found.add("ctxflow");
  return [...found].map((dialect) => ({
    dialect,
    conventionVersion: conventionVersion(input, dialect),
  }));
}

/** Adapters by dialect and convention version. Immutable once built. */
export class AdapterRegistry {
  /** `stages`: `name@version` of the steps after the adapters that change what is written. */
  constructor(
    private readonly adapters: readonly Adapter[],
    private readonly stages: readonly string[] = [],
  ) {}

  /**
   * `name@version` of every adapter and stage, sorted and comma-joined: what a skipped event
   * records, and what tells a chain that its rows are stale (it is replayed).
   */
  versionTag(): string {
    return [
      ...this.adapters.map((a) => `${a.name}@${a.version}`),
      ...this.stages,
    ]
      .sort()
      .join(",");
  }

  /** Adapters that apply to a span: for each detected dialect, those that support its version. */
  select(input: AdapterInput): Adapter[] {
    const detections = detectDialects(input);
    return this.adapters.filter((adapter) =>
      detections.some(
        (d) =>
          d.dialect === adapter.dialect &&
          adapter.supports(d.conventionVersion),
      ),
    );
  }
}
