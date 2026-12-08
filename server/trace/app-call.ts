/**
 * The `app_*` columns: an HTTP, database or MCP call the span makes (client span) or the request it serves
 * (server span). Never content: no query text, no URL query, no header, no argument.
 *
 * Application calls have no `ctxflow.call.*` attribute yet, so this is a second native input of the projection:
 * it reads the OTel core keys (`http.*`, `url.*`, `db.*`, `server.*`, `mcp.*`, `jsonrpc.*`) itself, after
 * `toCanonical`, and not the compatibility table. When `ctxflow.call.*` exists, these reads become rows of the
 * `otel-core` dialect and this file reads only the canonical keys. A span that is a model call
 * (`ctxflow.llm.operation`) is not a call it makes. Nothing is read from the span name.
 *
 * A database span is a call only with an operation, a table or a query summary (a connection open is not one);
 * an HTTP span with only a response status code (the ASGI `http send` spans) is not a call either.
 */
import {
  deriveAccess,
  deriveTemplate,
  dbVerb,
  isMcpProtocolMethod,
  normalizeHttpMethod,
  parseDeclaredOperation,
  parseGraphqlType,
  safeTarget,
} from "../../shared/operation-access";
import { DATA_OPERATION } from "../semconv/generated";
import type { span } from "../db/schema";
import type { Attributes } from "../normalize/types";
import {
  DERIVED_URL_SOURCE_KEY,
  mcpServerName,
  nonEmpty,
  UNKNOWN_MCP_SERVER,
} from "../normalize/values";
import { requestOf } from "./request";

/** The `app_*` columns of `span`. */
export type AppColumns = Required<
  Pick<
    typeof span.$inferInsert,
    | "appProtocol"
    | "appOperation"
    | "appHost"
    | "appPort"
    | "appTarget"
    | "appTargetTemplate"
    | "appSystem"
    | "appStatusCode"
    | "appAccess"
    | "appScheme"
    | "appSide"
    | "appTemplateDerived"
    | "appServer"
    | "appDeclaredOp"
    | "appAccessBasis"
    | "appProtocolCall"
    | "appGraphqlType"
    | "appStatus"
    | "appAdapter"
  >
>;

/** What the call part of the projection reads besides the attributes: the structure of the span. */
export interface CallStructure {
  /** OTLP `SpanKind`: UNSPECIFIED 0, INTERNAL 1, SERVER 2, CLIENT 3. */
  kind: number;
  statusCode: number;
  serviceName: string | undefined;
  /** The span is a model call (`ctxflow.llm.operation`): not a call it makes. */
  isModelCall: boolean;
}

/** One call of the span, before it becomes columns. */
interface Call {
  protocol: "http" | "db" | "mcp";
  side: "client" | "server";
  operation?: string;
  scheme?: string;
  host?: string;
  port?: number;
  target?: string;
  targetTemplate?: string;
  templateDerived: boolean;
  system?: string;
  serverName?: string;
  statusCode?: number;
  status: "ok" | "error";
  declaredOperation?: ReturnType<typeof parseDeclaredOperation>;
  graphqlType?: ReturnType<typeof parseGraphqlType>;
  access: ReturnType<typeof deriveAccess>["access"];
  accessBasis: ReturnType<typeof deriveAccess>["basis"];
  protocolCall: boolean;
  pairId?: string;
}

const KIND_UNSPECIFIED = 0;
const KIND_INTERNAL = 1;
const KIND_SERVER = 2;
const KIND_CLIENT = 3;
const STATUS_ERROR = 2;

const MCP_METHOD_NAME = "mcp.method.name";
const MCP_TOOLS_CALL = "tools/call";
/** MCP requests a server sends to a client: the address of the span is not the server's. */
const SERVER_TO_CLIENT_METHODS: ReadonlySet<string> = new Set([
  "sampling/createMessage",
  "roots/list",
  "elicitation/create",
]);
/** The keys that say a span is an HTTP request made (a response status code alone is not one). */
const HTTP_KEYS = [
  "http.request.method",
  "http.method",
  "url.template",
  "url.path",
  "url.scheme",
  DERIVED_URL_SOURCE_KEY,
] as const;
const DB_SYSTEM_KEYS = ["db.system.name", "db.system"] as const;
/** The keys that say what a database call asks. */
const DB_ASKS_KEYS = [
  "db.operation.name",
  "db.operation",
  "db.collection.name",
  "db.sql.table",
  "db.query.summary",
] as const;

/** Non-empty string attribute of the first key that has one (new key first). */
function str(a: Attributes, ...keys: string[]): string | undefined {
  for (const key of keys) {
    const v = nonEmpty(a.string(key));
    if (v !== undefined) return v;
  }
  return undefined;
}

/** A TCP port from the first key that holds an integer from 0 to 65535. */
function port(a: Attributes, ...keys: string[]): number | undefined {
  for (const key of keys) {
    const n = a.number(key);
    if (n !== undefined && Number.isInteger(n) && n >= 0 && n <= 65535) {
      return n;
    }
  }
  return undefined;
}

const hasAny = (a: Attributes, keys: readonly string[]): boolean =>
  keys.some((k) => a.has(k));

/**
 * Id that pairs the client and server sides of a call: the MCP JSON-RPC id together with the MCP session id. A
 * JSON-RPC id is unique only inside one session, so without a session id there is no explicit pair id.
 */
export function mcpPairId(a: Attributes): string | undefined {
  const session = str(a, "mcp.session.id");
  if (session === undefined) return undefined;
  const rpc =
    str(a, "jsonrpc.request.id") ?? a.number("jsonrpc.request.id")?.toString();
  return rpc === undefined ? undefined : `${session}:${rpc}`;
}

/**
 * Name of the MCP server of a `tools/call` span: a server span names itself, a client span names the address it
 * called, and a span that tells nothing is "Unknown server". Undefined when the span is not a `tools/call`.
 */
export function mcpToolServer(
  a: Attributes,
  s: Pick<CallStructure, "kind" | "serviceName">,
): string | undefined {
  if (str(a, MCP_METHOD_NAME) !== MCP_TOOLS_CALL) return undefined;
  const side = s.kind === KIND_SERVER ? "server" : "client";
  return (
    mcpServerName(
      side,
      nonEmpty(s.serviceName),
      str(a, "server.address", "net.peer.name"),
      port(a, "server.port", "net.peer.port"),
    ) ?? UNKNOWN_MCP_SERVER
  );
}

/** Declared operation and own GraphQL type of the span, valid values only. */
function declaredOf(
  a: Attributes,
): Pick<Call, "declaredOperation" | "graphqlType"> {
  return {
    declaredOperation: parseDeclaredOperation(str(a, DATA_OPERATION)),
    graphqlType: parseGraphqlType(str(a, "graphql.operation.type")),
  };
}

function httpCall(a: Attributes, failed: boolean): Call {
  const rawMethod = str(a, "http.request.method", "http.method");
  const method =
    rawMethod === undefined ? undefined : normalizeHttpMethod(rawMethod);
  const template = str(a, "url.template");
  const path = str(a, "url.path");
  const target = nonEmpty(safeTarget(template ?? path ?? ""));
  const derived =
    template === undefined && target !== undefined
      ? deriveTemplate(target)
      : undefined;
  // A path with no id in it is its own template: nothing was derived.
  const derivedTemplate = derived === target ? undefined : derived;
  const code =
    a.number("http.response.status_code") ?? a.number("http.status_code");
  const declared = declaredOf(a);
  const { access, basis } = deriveAccess({
    protocol: "http",
    declared: declared.declaredOperation,
    graphqlType: declared.graphqlType,
    method,
  });
  return {
    protocol: "http",
    side: "client",
    operation: method,
    scheme: str(a, "url.scheme"),
    host: str(a, "server.address", "net.peer.name"),
    port: port(a, "server.port", "net.peer.port"),
    target,
    targetTemplate: template === undefined ? derived : target,
    templateDerived: derivedTemplate !== undefined,
    statusCode:
      code !== undefined && Number.isInteger(code) && code >= 0
        ? code
        : undefined,
    status: failed ? "error" : "ok",
    ...declared,
    access,
    accessBasis: basis,
    protocolCall: false,
  };
}

function dbCall(a: Attributes, failed: boolean): Call {
  const verb = dbVerb(str(a, "db.operation.name", "db.operation"));
  const target = str(
    a,
    "db.collection.name",
    "db.sql.table",
    "db.query.summary",
  );
  const declared = declaredOf(a);
  const { access, basis } = deriveAccess({
    protocol: "db",
    declared: declared.declaredOperation,
    graphqlType: declared.graphqlType,
    method: verb,
  });
  return {
    protocol: "db",
    side: "client",
    operation: verb,
    system: str(a, "db.system.name", "db.system"),
    host: str(a, "server.address", "net.peer.name"),
    port: port(a, "server.port", "net.peer.port"),
    // A table needs no template: it is its own group key.
    target,
    targetTemplate: target,
    templateDerived: false,
    status: failed ? "error" : "ok",
    ...declared,
    access,
    accessBasis: basis,
    protocolCall: false,
  };
}

/**
 * An MCP call of any method but `tools/call` (that one is a tool call). The server is the `service.name` of a server
 * span; a client span names its server by address.
 */
function mcpCall(
  a: Attributes,
  s: CallStructure,
  method: string,
  failed: boolean,
): Call {
  const side = s.kind === KIND_SERVER ? "server" : "client";
  const service = nonEmpty(s.serviceName);
  const address = str(a, "server.address", "net.peer.name");
  const portNumber = port(a, "server.port", "net.peer.port");
  // A request the server makes to the client: the process that sends it (the CLIENT span) is the MCP server.
  const serverName = SERVER_TO_CLIENT_METHODS.has(method)
    ? side === "client" && service !== undefined
      ? service.startsWith("unknown_service")
        ? undefined
        : service
      : undefined
    : mcpServerName(side, service, address, portNumber);
  const resource = str(a, "mcp.resource.uri");
  const declared = declaredOf(a);
  const { access, basis } = deriveAccess({
    protocol: "mcp",
    declared: declared.declaredOperation,
    graphqlType: declared.graphqlType,
    method,
  });
  return {
    protocol: "mcp",
    side,
    pairId: mcpPairId(a),
    operation: method,
    host: address,
    port: portNumber,
    target: resource === undefined ? undefined : nonEmpty(safeTarget(resource)),
    templateDerived: false,
    serverName,
    status: failed ? "error" : "ok",
    ...declared,
    access,
    accessBasis: basis,
    protocolCall: isMcpProtocolMethod(method),
  };
}

/** HTTP or database client call kinds: a SERVER span is a request received, not a call made. */
const isClientLike = (kind: number): boolean =>
  kind === KIND_CLIENT || kind === KIND_INTERNAL || kind === KIND_UNSPECIFIED;

/** The call the span makes, if it makes one. */
function callOf(a: Attributes, s: CallStructure): Call | undefined {
  const failed = s.statusCode === STATUS_ERROR || a.has("error.type");
  const mcpMethod = str(a, MCP_METHOD_NAME);
  if (mcpMethod !== undefined) {
    return mcpMethod === MCP_TOOLS_CALL
      ? undefined
      : mcpCall(a, s, mcpMethod, failed);
  }
  if (!isClientLike(s.kind) || s.isModelCall) return undefined;
  // A database span may carry HTTP keys too (a REST database): it is a database call.
  if (hasAny(a, DB_SYSTEM_KEYS)) {
    return hasAny(a, DB_ASKS_KEYS) ? dbCall(a, failed) : undefined;
  }
  if (hasAny(a, HTTP_KEYS)) return httpCall(a, failed);
  return hasAny(a, DB_ASKS_KEYS) ? dbCall(a, failed) : undefined;
}

/** The `app_*` columns of the span, and the MCP pair id of the call. All null when the span says no call or request. */
export function appColumns(
  a: Attributes,
  s: CallStructure,
): { columns: AppColumns; pairId: string | null } {
  const call = callOf(a, s);
  const request = requestOf(s.kind === KIND_SERVER ? "server" : "client", a);
  return {
    pairId: call?.pairId ?? null,
    columns: {
      appProtocol: call?.protocol ?? request.appProtocol,
      appOperation: call?.operation ?? request.appOperation,
      appHost: call?.host ?? null,
      appPort: call?.port ?? null,
      appTarget: call?.target ?? request.appTarget,
      appTargetTemplate: call?.targetTemplate ?? null,
      appSystem: call?.system ?? null,
      appStatusCode: call?.statusCode ?? request.appStatusCode,
      appAccess: call?.access ?? null,
      appScheme: call?.scheme ?? null,
      // A request the span serves (`requestOf`) is a SERVER span.
      appSide: call?.side ?? (request.appProtocol === null ? null : "server"),
      appTemplateDerived: call?.templateDerived ?? null,
      appServer: call?.serverName ?? null,
      appDeclaredOp: call?.declaredOperation ?? null,
      appAccessBasis: call?.accessBasis ?? null,
      appProtocolCall: call?.protocolCall ?? null,
      appGraphqlType:
        call?.graphqlType ??
        parseGraphqlType(a.string("graphql.operation.type")) ??
        null,
      appStatus: call?.status ?? null,
      appAdapter: null,
    },
  };
}
