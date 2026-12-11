/**
 * The `app_*` columns: an HTTP, database or MCP call the span makes (client span) or the request it serves
 * (server span). Never content: no query text, no URL query, no header, no argument.
 *
 * Reads only the canonical `ctxflow.call.*` attributes (and `ctxflow.call.status`, which the compatibility table
 * sets from `error.type`): the OTel `http.*`, `url.*`, `db.*`, `server.*`, `mcp.*` and `jsonrpc.*` keys are rows of
 * the `otel-core` and `otel-genai` dialects. A span that is a model call (`ctxflow.llm.operation`) is not a call it
 * makes. Nothing is read from the span name.
 *
 * A database span is a call only with an operation or a target (a connection open is not one); an HTTP span with
 * only a response status code (the ASGI `http send` spans) has no protocol, so it is not a call either.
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
import {
  CALL_GRAPHQL_TYPE,
  CALL_HOST,
  CALL_OPERATION,
  CALL_PAIR_ID,
  CALL_PORT,
  CALL_PROTOCOL,
  CALL_SCHEME,
  CALL_SERVER,
  CALL_STATUS,
  CALL_STATUS_CODE,
  CALL_SYSTEM,
  CALL_TARGET,
  CALL_TARGET_TEMPLATE,
  DATA_OPERATION,
} from "../semconv/generated";
import type { span } from "../db/schema";
import type { Attributes } from "./types";
import { mcpServerName, nonEmpty, UNKNOWN_MCP_SERVER } from "./values";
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

const MCP_TOOLS_CALL = "tools/call";
/** MCP requests a server sends to a client: the address of the span is not the server's. */
const SERVER_TO_CLIENT_METHODS: ReadonlySet<string> = new Set([
  "sampling/createMessage",
  "roots/list",
  "elicitation/create",
]);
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

/** The id that pairs the client and server sides of an MCP call (`<mcp session id>:<json-rpc id>`). */
export function mcpPairId(a: Attributes): string | undefined {
  return str(a, CALL_PAIR_ID);
}

/** The server of the call: declared (`ctxflow.call.server`), else named by the span (a server span) or its address. */
function serverOf(
  a: Attributes,
  s: Pick<CallStructure, "kind" | "serviceName">,
): string | undefined {
  const side = s.kind === KIND_SERVER ? "server" : "client";
  return (
    str(a, CALL_SERVER) ??
    mcpServerName(
      side,
      nonEmpty(s.serviceName),
      str(a, CALL_HOST),
      port(a, CALL_PORT),
    )
  );
}

/**
 * Name of the MCP server of a `tools/call` span: a server span names itself, a client span names the address it
 * called, and a span that tells nothing is "Unknown server". Undefined when the span is not a `tools/call`.
 */
export function mcpToolServer(
  a: Attributes,
  s: Pick<CallStructure, "kind" | "serviceName">,
): string | undefined {
  if (
    str(a, CALL_PROTOCOL) !== "mcp" ||
    str(a, CALL_OPERATION) !== MCP_TOOLS_CALL
  )
    return undefined;
  return serverOf(a, s) ?? UNKNOWN_MCP_SERVER;
}

/** Declared operation and own GraphQL type of the span, valid values only. */
function declaredOf(
  a: Attributes,
): Pick<Call, "declaredOperation" | "graphqlType"> {
  return {
    declaredOperation: parseDeclaredOperation(str(a, DATA_OPERATION)),
    graphqlType: parseGraphqlType(str(a, CALL_GRAPHQL_TYPE)),
  };
}

function httpCall(a: Attributes, failed: boolean): Call {
  const rawMethod = str(a, CALL_OPERATION);
  const method =
    rawMethod === undefined ? undefined : normalizeHttpMethod(rawMethod);
  const template = str(a, CALL_TARGET_TEMPLATE);
  const path = str(a, CALL_TARGET);
  const target = nonEmpty(safeTarget(template ?? path ?? ""));
  const derived =
    template === undefined && target !== undefined
      ? deriveTemplate(target)
      : undefined;
  // A path with no id in it is its own template: nothing was derived.
  const derivedTemplate = derived === target ? undefined : derived;
  const code = a.number(CALL_STATUS_CODE);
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
    scheme: str(a, CALL_SCHEME),
    host: str(a, CALL_HOST),
    port: port(a, CALL_PORT),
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
  const verb = dbVerb(str(a, CALL_OPERATION));
  const target = str(a, CALL_TARGET);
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
    system: str(a, CALL_SYSTEM),
    host: str(a, CALL_HOST),
    port: port(a, CALL_PORT),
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

/** The MCP server that sends a request to the client: the service of the CLIENT span, unless it is `unknown_service*`. */
function senderOf(
  side: "client" | "server",
  service: string | undefined,
): string | undefined {
  if (side !== "client" || service === undefined) return undefined;
  return service.startsWith("unknown_service") ? undefined : service;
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
  // A request the server makes to the client: the process that sends it (the CLIENT span) is the MCP server.
  const serverName = SERVER_TO_CLIENT_METHODS.has(method)
    ? senderOf(side, service)
    : serverOf(a, s);
  const resource = str(a, CALL_TARGET);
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
    host: str(a, CALL_HOST),
    port: port(a, CALL_PORT),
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
  // `ctxflow.call.status` is `error` when the span carries `error.type` (a row of the otel-core dialect).
  const failed =
    s.statusCode === STATUS_ERROR || str(a, CALL_STATUS) === "error";
  const protocol = str(a, CALL_PROTOCOL);
  const operation = str(a, CALL_OPERATION);
  if (protocol === "mcp") {
    return operation === undefined || operation === MCP_TOOLS_CALL
      ? undefined
      : mcpCall(a, s, operation, failed);
  }
  if (!isClientLike(s.kind) || s.isModelCall) return undefined;
  if (protocol === "http") return httpCall(a, failed);
  // A database span is a call only when it asks something.
  return protocol === "db" &&
    (operation !== undefined || str(a, CALL_TARGET) !== undefined)
    ? dbCall(a, failed)
    : undefined;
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
        parseGraphqlType(str(a, CALL_GRAPHQL_TYPE)) ??
        null,
      appStatus: call?.status ?? null,
      appAdapter: null,
    },
  };
}
