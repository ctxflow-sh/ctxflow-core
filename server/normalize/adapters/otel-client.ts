import { DATA_OPERATION } from "../../semconv/generated";
import {
  deriveAccess,
  deriveTemplate,
  dbVerb,
  isMcpProtocolMethod,
  normalizeHttpMethod,
  parseDeclaredOperation,
  parseGraphqlType,
  safeTarget,
} from "../../../shared/operation-access";
import {
  emptyEntities,
  type Adapter,
  type AdapterInput,
  type Entities,
  type OperationDraft,
  type Provenance,
} from "../../trace/types";
import {
  DERIVED_URL_SOURCE_KEY,
  mcpServerName,
  nanoToDate,
  nonEmpty,
} from "../../trace/values";
import { MODEL_TRANSPORT_OPERATIONS, pairId } from "./otel-genai";

/**
 * Client call adapter (6-2 T5). Reads the OpenTelemetry standard keys of an HTTP client call, a
 * database client call and an MCP call that is not a `tools/call` (that one is a tool call of
 * `otel-genai`), and gives one operation draft per span. No `ctxflow.*` key but the declared
 * operation (`ctxflow.data.operation`). Never reads content: not `db.query.text`, not `url.full`
 * (the ingest took it off the span), not `graphql.document`, not MCP arguments.
 *
 * | Span                                                    | Operation                  |
 * | ------------------------------------------------------- | -------------------------- |
 * | `mcp.method.name` other than `tools/call`               | `mcp`                      |
 * | HTTP request keys, kind CLIENT, INTERNAL or UNSPECIFIED  | `http`                     |
 * | DB client keys, kind CLIENT, INTERNAL or UNSPECIFIED     | `db`                       |
 *
 * Not calls: an HTTP span with only a response status code (the ASGI `http send` spans) and a
 * `connect` database span with no operation or table (a connection open).
 *
 * New key first, old key as fallback (`http.request.method`, `http.method`...). The HTTP and DB
 * target is `url.template` (else `url.path`) and `db.collection.name` (else `db.query.summary`).
 * Access: see `operation-access.ts`. A span without timestamps starts at the reception of its
 * event and has no end. Confidence is `declared`, method `attribute`.
 */
const ADAPTER = "otel-client";
// 1: first version (6-2 T5). 2: review fixes (userinfo, model spans, times, server-to-client MCP).
// 3: a server-to-client MCP request is named by the sending (CLIENT) span's service (6-2 review I1).
// 4: the stored operation keeps what decided its access (`access_basis`).
// 5: an HTTP call under the client side of an MCP call is its transport (`mcp_transport`); nested twins fold only with the same target.
// 6: a lowercase slug with separators is not an id in the derived template.
// 7: an HTTP span with only a response status code (ASGI `http send`) and a database `connect` span are not calls.
const VERSION = "7";

/** OTLP `SpanKind` values: UNSPECIFIED, INTERNAL, SERVER, CLIENT. */
const KIND_UNSPECIFIED = 0;
const KIND_INTERNAL = 1;
const KIND_SERVER = 2;
const KIND_CLIENT = 3;

const MCP_METHOD_NAME = "mcp.method.name";
const MCP_TOOLS_CALL = "tools/call";
/** MCP requests a server sends to a client: the address of the span is not the server's. */
export const SERVER_TO_CLIENT_METHODS: ReadonlySet<string> = new Set([
  "sampling/createMessage",
  "roots/list",
  "elicitation/create",
]);
/**
 * The keys that say a span is an HTTP request made. The response status code is not one: the ASGI
 * instrumentation puts it on its INTERNAL `http send` spans, which are not calls.
 */
const HTTP_KEYS = [
  "http.request.method",
  "http.method",
  "url.template",
  "url.path",
  "url.scheme",
  DERIVED_URL_SOURCE_KEY,
] as const;
const DB_SYSTEM_KEYS = ["db.system.name", "db.system"] as const;
const DB_KEYS = [
  "db.system.name",
  "db.system",
  "db.operation.name",
  "db.operation",
  "db.collection.name",
  "db.sql.table",
  "db.query.summary",
] as const;

/** Non-empty string attribute of the first key that has one (new key first). */
function str(input: AdapterInput, ...keys: string[]): string | undefined {
  for (const key of keys) {
    const v = nonEmpty(input.spanAttributes.string(key));
    if (v !== undefined) return v;
  }
  return undefined;
}

/** A TCP port from the first key that holds an integer from 0 to 65535. */
function port(input: AdapterInput, ...keys: string[]): number | undefined {
  for (const key of keys) {
    const n = input.spanAttributes.number(key);
    if (n !== undefined && Number.isInteger(n) && n >= 0 && n <= 65535) {
      return n;
    }
  }
  return undefined;
}

/**
 * `Date` of a span time; an OTLP zero means "not set". A span without a start takes the reception
 * time and has no end (no negative duration); an end before the start is dropped.
 */
function spanTimes(input: AdapterInput): { startedAt: Date; endedAt?: Date } {
  const { startTimeUnixNano, endTimeUnixNano } = input.span;
  if (BigInt(startTimeUnixNano) === 0n) return { startedAt: input.receivedAt };
  const startedAt = nanoToDate(startTimeUnixNano);
  if (BigInt(endTimeUnixNano) === 0n) return { startedAt };
  const endedAt = nanoToDate(endTimeUnixNano);
  return endedAt.getTime() < startedAt.getTime()
    ? { startedAt }
    : { startedAt, endedAt };
}

/** Shared parts of every operation of one span. */
function base(
  input: AdapterInput,
  protocol: OperationDraft["protocol"],
  prov: Provenance,
): Omit<
  OperationDraft,
  "side" | "access" | "accessBasis" | "protocolCall" | "templateDerived"
> {
  const { span } = input;
  const service = nonEmpty(input.resourceAttributes.string("service.name"));
  const failed =
    span.status.code === 2 || input.spanAttributes.has("error.type");
  return {
    traceId: span.traceId,
    spanRef: span.spanId,
    parentSpanId: span.parentSpanId,
    ...(service === undefined || service.startsWith("unknown_service")
      ? {}
      : { serviceName: service }),
    protocol,
    status: failed ? "error" : "ok",
    ...spanTimes(input),
    prov,
  };
}

/** Declared operation and own GraphQL type of the span, valid values only. */
function declaredOf(input: AdapterInput): {
  declaredOperation?: NonNullable<OperationDraft["declaredOperation"]>;
  graphqlType?: NonNullable<OperationDraft["graphqlType"]>;
} {
  const declaredOperation = parseDeclaredOperation(str(input, DATA_OPERATION));
  const graphqlType = parseGraphqlType(str(input, "graphql.operation.type"));
  return {
    ...(declaredOperation === undefined ? {} : { declaredOperation }),
    ...(graphqlType === undefined ? {} : { graphqlType }),
  };
}

function httpOperation(input: AdapterInput, prov: Provenance): OperationDraft {
  const rawMethod = str(input, "http.request.method", "http.method");
  const method =
    rawMethod === undefined ? undefined : normalizeHttpMethod(rawMethod);
  const template = str(input, "url.template");
  const path = str(input, "url.path");
  const target = nonEmpty(safeTarget(template ?? path ?? ""));
  const derived =
    template === undefined && target !== undefined
      ? deriveTemplate(target)
      : undefined;
  // A path with no id in it is its own template: nothing was derived.
  const derivedTemplate = derived === target ? undefined : derived;
  const templateOf = template === undefined ? derived : target;
  const code =
    input.spanAttributes.number("http.response.status_code") ??
    input.spanAttributes.number("http.status_code");
  const host = str(input, "server.address", "net.peer.name");
  const portNumber = port(input, "server.port", "net.peer.port");
  const scheme = str(input, "url.scheme");
  const declared = declaredOf(input);
  const { access, basis } = deriveAccess({
    protocol: "http",
    declared: declared.declaredOperation,
    graphqlType: declared.graphqlType,
    method,
  });
  return {
    ...base(input, "http", prov),
    side: "client",
    ...(method === undefined ? {} : { operation: method }),
    ...(scheme === undefined ? {} : { scheme }),
    ...(host === undefined ? {} : { host }),
    ...(portNumber === undefined ? {} : { port: portNumber }),
    ...(target === undefined ? {} : { target }),
    ...(templateOf === undefined ? {} : { targetTemplate: templateOf }),
    templateDerived: derivedTemplate !== undefined,
    ...(code !== undefined && Number.isInteger(code) && code >= 0
      ? { statusCode: code }
      : {}),
    ...declared,
    access,
    accessBasis: basis,
    protocolCall: false,
  };
}

function dbOperation(input: AdapterInput, prov: Provenance): OperationDraft {
  const verb = dbVerb(str(input, "db.operation.name", "db.operation"));
  const target = str(
    input,
    "db.collection.name",
    "db.sql.table",
    "db.query.summary",
  );
  const system = str(input, "db.system.name", "db.system");
  const host = str(input, "server.address", "net.peer.name");
  const portNumber = port(input, "server.port", "net.peer.port");
  const declared = declaredOf(input);
  const { access, basis } = deriveAccess({
    protocol: "db",
    declared: declared.declaredOperation,
    graphqlType: declared.graphqlType,
    method: verb,
  });
  return {
    ...base(input, "db", prov),
    side: "client",
    ...(verb === undefined ? {} : { operation: verb }),
    ...(system === undefined ? {} : { system }),
    ...(host === undefined ? {} : { host }),
    ...(portNumber === undefined ? {} : { port: portNumber }),
    // A table needs no template: it is its own group key.
    ...(target === undefined ? {} : { target, targetTemplate: target }),
    templateDerived: false,
    ...declared,
    access,
    accessBasis: basis,
    protocolCall: false,
  };
}

/** The `service.name` of the CLIENT span of a server-to-client request: the MCP server that sends it. */
function sendingService(
  side: "client" | "server",
  service: string | undefined,
): string | undefined {
  if (side !== "client" || service === undefined) return undefined;
  return service.startsWith("unknown_service") ? undefined : service;
}

/**
 * MCP call of any method but `tools/call`. The server is the `service.name` of a server span
 * (D19); a client span names its server by address, and `dedup` takes the paired server span's
 * name when it has one. A client span with no address leaves `serverName` unset.
 */
function mcpOperation(
  input: AdapterInput,
  method: string,
  prov: Provenance,
): OperationDraft {
  const side = input.span.kind === KIND_SERVER ? "server" : "client";
  const service = nonEmpty(input.resourceAttributes.string("service.name"));
  const address = str(input, "server.address", "net.peer.name");
  const portNumber = port(input, "server.port", "net.peer.port");
  // A request the server makes to the client: the process that sends it (the CLIENT span) is the
  // MCP server, so its `service.name` names it; the receiving span leaves it to pairing (I1).
  const serverName = SERVER_TO_CLIENT_METHODS.has(method)
    ? sendingService(side, service)
    : mcpServerName(side, service, address, portNumber);
  const resource = str(input, "mcp.resource.uri");
  const target =
    resource === undefined ? undefined : nonEmpty(safeTarget(resource));
  const pair = pairId(input);
  const declared = declaredOf(input);
  const { access, basis } = deriveAccess({
    protocol: "mcp",
    declared: declared.declaredOperation,
    graphqlType: declared.graphqlType,
    method,
  });
  return {
    ...base(input, "mcp", prov),
    side,
    ...(pair === undefined ? {} : { pairId: pair }),
    operation: method,
    ...(address === undefined ? {} : { host: address }),
    ...(portNumber === undefined ? {} : { port: portNumber }),
    ...(target === undefined ? {} : { target }),
    templateDerived: false,
    ...(serverName === undefined ? {} : { serverName }),
    ...declared,
    access,
    accessBasis: basis,
    protocolCall: isMcpProtocolMethod(method),
  };
}

/** HTTP or DB client call kinds: a SERVER span is a request received, not a call made. */
function isClientLike(kind: number): boolean {
  return (
    kind === KIND_CLIENT || kind === KIND_INTERNAL || kind === KIND_UNSPECIFIED
  );
}

/**
 * A database connection open (SQLAlchemy's `connect` span): the span is named `connect` and says no
 * operation, table or summary. It asks the database nothing, so it is no data call.
 */
function isConnectionOpen(input: AdapterInput): boolean {
  return (
    input.span.name.toLowerCase() === "connect" &&
    str(
      input,
      "db.operation.name",
      "db.operation",
      "db.collection.name",
      "db.sql.table",
      "db.query.summary",
    ) === undefined
  );
}

/** A GenAI inference or embeddings span, or an OpenInference LLM span: the model call, not a call it makes. */
function isModelCall(input: AdapterInput): boolean {
  if (MODEL_TRANSPORT_OPERATIONS.has(str(input, "gen_ai.operation.name") ?? ""))
    return true;
  return str(input, "openinference.span.kind") === "LLM";
}

function hasAny(input: AdapterInput, keys: readonly string[]): boolean {
  return keys.some((k) => input.spanAttributes.has(k));
}

export const otelClientAdapter: Adapter = {
  name: ADAPTER,
  version: VERSION,
  dialect: "otel-client",
  // The keys read are the stable names and their old ones: every convention version (or none).
  supports: () => true,
  normalize(input) {
    const out: Entities = emptyEntities();
    const prov: Provenance = {
      confidence: "declared",
      method: "attribute",
      adapter: ADAPTER,
      adapterVersion: VERSION,
      evidenceSeqs: [input.seq],
    };
    const mcpMethod = str(input, MCP_METHOD_NAME);
    if (mcpMethod !== undefined) {
      if (mcpMethod !== MCP_TOOLS_CALL) {
        out.operations.push(mcpOperation(input, mcpMethod, prov));
      }
      return out;
    }
    if (!isClientLike(input.span.kind) || isModelCall(input)) return out;
    // A database span may carry HTTP keys too (a REST database): it is a database call.
    if (hasAny(input, DB_SYSTEM_KEYS)) {
      if (!isConnectionOpen(input))
        out.operations.push(dbOperation(input, prov));
    } else if (hasAny(input, HTTP_KEYS))
      out.operations.push(httpOperation(input, prov));
    else if (hasAny(input, DB_KEYS))
      out.operations.push(dbOperation(input, prov));
    return out;
  },
};
