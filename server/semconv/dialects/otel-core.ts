import { CONVERSATION_ID, END_USER_ID, TOOL_STATUS } from "../generated.ts";
import type { Dialect } from "./types.ts";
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

/**
 * OTel core conventions. `session.id` is the conversation and `user.id` or `enduser.id` the end user. A span with
 * `error.type` failed: its tool call has the status `error`.
 *
 * Application calls (HTTP, database, MCP: `http.*`, `url.*`, `db.*`, `server.*`, `mcp.*`, `jsonrpc.*`) have no
 * `ctxflow.call.*` attribute yet. They are not rows of this table: the unpacker reads these OTel core keys itself,
 * as a second native input (see `app-call.ts`).
 */
export const compat: Dialect["compat"] = [
  { source: "session.id", target: CONVERSATION_ID },
  { source: "user.id", target: END_USER_ID },
  { source: "enduser.id", target: END_USER_ID },
  {
    source: "error.type",
    when: [when.present("error.type")],
    target: TOOL_STATUS,
    transform: { kind: "const", value: "error" },
  },
];

export const otel_core: Dialect = {
  name: "otel-core",
  version: "1.45.0",
  spec: "https://github.com/open-telemetry/semantic-conventions/tree/v1.45.0/docs/registry/attributes",
  content,
  compat,
};
