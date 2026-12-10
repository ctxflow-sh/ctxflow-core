import { DERIVED_URL_SOURCE_KEY } from "../../normalize/derived-keys.ts";
import {
  CALL_GRAPHQL_TYPE,
  CALL_HOST,
  CALL_OPERATION,
  CALL_PORT,
  CALL_PROTOCOL,
  CALL_SCHEME,
  CALL_STATUS,
  CALL_STATUS_CODE,
  CALL_SYSTEM,
  CALL_TARGET,
  CALL_TARGET_TEMPLATE,
  CONVERSATION_ID,
  END_USER_ID,
} from "../generated.ts";
import type { CompatRow, Dialect } from "./types.ts";
import { when } from "./types.ts";

/**
 * otel-core 1.45.0: content patterns reviewed against https://github.com/open-telemetry/semantic-conventions/tree/v1.45.0/docs/registry/attributes
 *
 * 2026-11-21. OpenTelemetry semantic conventions v1.45.0 (core, not GenAI). Read the `exception.*` registry (`exception.md`). `exception.message` and `exception.stacktrace` are dropped: they are written by `record_exception` and can quote prompts, user data or secrets. They are event attributes of the `exception` event, so the core stores them apart there. Left out on purpose: `exception.type` and `exception.escaped` (class name and flag). The span name and `status.description` are not attributes and are out of scope. 2026-11-25: also `db.query.text` (database registry) and the deprecated `db.statement`: the query text can hold literal values (user data). They are the source of `ctxflow.data.query_hash`. 2026-12-02: also the URL keys `url.full` and `url.query` (and the deprecated `http.url` and `http.target`), which can carry ids, tokens or personal data in the path or the query, and `graphql.document`, which holds the text of a GraphQL operation with its literal values. `url.path` is not content.
 */
export const content: Dialect["content"] = [
  {
    pattern: "exception.message",
    brief: "Exception message, may quote user data.",
  },
  {
    pattern: "exception.stacktrace",
    brief: "Stack trace, may contain argument values and message text.",
  },
  {
    pattern: "db.query.text",
    brief: "Database query text, may hold literal values (user data).",
  },
  { pattern: "db.statement", brief: "Deprecated name of db.query.text." },
  {
    pattern: "url.full",
    brief: "Full request URL, may hold userinfo, query values or ids.",
  },
  {
    pattern: "url.query",
    brief: "Query string of the URL, may hold tokens or user data.",
  },
  { pattern: "http.url", brief: "Deprecated name of url.full." },
  {
    pattern: "http.target",
    brief: "Deprecated path and query of the request, may hold query values.",
  },
  {
    pattern: "graphql.document",
    brief: "GraphQL operation text, may hold literal values (user data).",
  },
];

const HTTP_KEYS = [
  "http.request.method",
  "http.method",
  "url.template",
  "url.path",
  "url.scheme",
  DERIVED_URL_SOURCE_KEY,
] as const;
const DB_SYSTEM_KEYS = ["db.system.name", "db.system"] as const;
const DB_ASKS_KEYS = [
  "db.operation.name",
  "db.operation",
  "db.collection.name",
  "db.sql.table",
  "db.query.summary",
] as const;

/**
 * An HTTP row applies to a span that is not a database span (it may carry HTTP keys too) and not an MCP span (MCP over
 * HTTP takes its target only from `mcp.resource.uri`).
 */
const NOT_MCP = [when.absent("mcp.method.name")];
const HTTP_ONLY = [
  ...NOT_MCP,
  ...DB_SYSTEM_KEYS.map((key) => when.absent(key)),
];

const constant = (value: string): CompatRow["transform"] => ({
  kind: "const",
  value,
});

/**
 * OTel core conventions. `session.id` is the conversation and `user.id` or `enduser.id` the end user. A span with
 * `error.type` failed: the call it makes has the status `error` (`ctxflow.call.status`), and so has its tool call.
 *
 * Application calls (HTTP, database; MCP is in the otel-genai file) become `ctxflow.call.*`. The protocol is the
 * first row that holds, in this order: a database span (it has a `db.system`; it may carry HTTP keys too), an HTTP
 * span, a database span with no system. The other call attributes follow the same order, so a database span
 * never takes its operation or target from HTTP keys. A response status code alone (the ASGI `http send` spans) is
 * not a call: no row gives a protocol for it. Nothing is content: no query text, URL query, header or argument.
 */
export const compat: Dialect["compat"] = [
  { source: "session.id", target: CONVERSATION_ID },
  { source: "user.id", target: END_USER_ID },
  { source: "enduser.id", target: END_USER_ID },
  {
    source: "error.type",
    when: [when.present("error.type")],
    target: CALL_STATUS,
    transform: constant("error"),
  },
  ...DB_SYSTEM_KEYS.map((source): CompatRow => ({
    source,
    target: CALL_PROTOCOL,
    transform: constant("db"),
  })),
  ...HTTP_KEYS.map((source): CompatRow => ({
    source,
    target: CALL_PROTOCOL,
    transform: constant("http"),
  })),
  ...DB_ASKS_KEYS.map((source): CompatRow => ({
    source,
    target: CALL_PROTOCOL,
    transform: constant("db"),
  })),
  // Operation: the HTTP method, else the database verb.
  { source: "http.request.method", when: HTTP_ONLY, target: CALL_OPERATION },
  { source: "http.method", when: HTTP_ONLY, target: CALL_OPERATION },
  { source: "db.operation.name", target: CALL_OPERATION },
  { source: "db.operation", target: CALL_OPERATION },
  // Target: the path (HTTP), else the table or query summary (database). The route is the template of a request served.
  { source: "url.path", when: HTTP_ONLY, target: CALL_TARGET },
  { source: "db.collection.name", when: NOT_MCP, target: CALL_TARGET },
  { source: "db.sql.table", when: NOT_MCP, target: CALL_TARGET },
  { source: "db.query.summary", when: NOT_MCP, target: CALL_TARGET },
  { source: "url.template", when: HTTP_ONLY, target: CALL_TARGET_TEMPLATE },
  { source: "http.route", when: HTTP_ONLY, target: CALL_TARGET_TEMPLATE },
  { source: "server.address", target: CALL_HOST },
  { source: "net.peer.name", target: CALL_HOST },
  { source: "server.port", target: CALL_PORT, transform: { kind: "to_int" } },
  { source: "net.peer.port", target: CALL_PORT, transform: { kind: "to_int" } },
  { source: "url.scheme", target: CALL_SCHEME },
  { source: "db.system.name", target: CALL_SYSTEM },
  { source: "db.system", target: CALL_SYSTEM },
  {
    source: "http.response.status_code",
    target: CALL_STATUS_CODE,
    transform: { kind: "to_int" },
  },
  {
    source: "http.status_code",
    target: CALL_STATUS_CODE,
    transform: { kind: "to_int" },
  },
  { source: "graphql.operation.type", target: CALL_GRAPHQL_TYPE },
];

export const otel_core: Dialect = {
  name: "otel-core",
  version: "1.45.0",
  spec: "https://github.com/open-telemetry/semantic-conventions/tree/v1.45.0/docs/registry/attributes",
  content,
  compat,
};
