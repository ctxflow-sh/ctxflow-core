import { z } from "zod";

/**
 * Read or write of a call and the route template used to group calls. Pure: the
 * mapping tables, the precedence and the template heuristic live here and nowhere else.
 *
 * Precedence per operation: `ctxflow.data.operation` declared on the span itself, then
 * `graphql.operation.type`, then the HTTP method, the first database verb or the MCP method, then
 * `unknown`. A value outside the tables is ignored, never an error.
 */

/** `access` of an operation as stored in `span.app_access`. */
export const ACCESS_VALUES = ["read", "write", "unknown"] as const;
export const operationAccessSchema = z.enum(ACCESS_VALUES);
export type OperationAccess = z.infer<typeof operationAccessSchema>;
/** What the app can declare with `ctxflow.data.operation`. */
export const DECLARED_OPERATION_VALUES = [
  "read",
  "write",
  "update",
  "delete",
] as const;
export const declaredOperationSchema = z.enum(DECLARED_OPERATION_VALUES);
export type DeclaredOperation = z.infer<typeof declaredOperationSchema>;
/** What decided `access` (the UI says "by method" for `method`). */
export const ACCESS_BASIS_VALUES = [
  "declared",
  "graphql",
  "method",
  "none",
] as const;
export const accessBasisSchema = z.enum(ACCESS_BASIS_VALUES);
type AccessBasis = z.infer<typeof accessBasisSchema>;

type Protocol = "http" | "db" | "mcp";
type GraphqlType = "query" | "mutation" | "subscription";

/** `access` of an operation with no rule: shown, never hidden. */
const UNKNOWN: OperationAccess = "unknown";

/** The declared operation when the value is one of `read | write | update | delete`, else undefined. */
export function parseDeclaredOperation(
  value: string | undefined,
): DeclaredOperation | undefined {
  return DECLARED_OPERATION_VALUES.find((v) => v === value);
}

/** `read` for a declared `read`; `write` for `write`, `update` and `delete`. */
function accessOfDeclared(declared: DeclaredOperation): OperationAccess {
  return declared === "read" ? "read" : "write";
}

/** The GraphQL operation type when it is one of the three, else undefined. */
export function parseGraphqlType(
  value: string | undefined,
): GraphqlType | undefined {
  return value === "query" || value === "mutation" || value === "subscription"
    ? value
    : undefined;
}

/** `query` and `subscription` read; `mutation` writes. */
function accessOfGraphqlType(type: GraphqlType): OperationAccess {
  return type === "mutation" ? "write" : "read";
}

/** Safe methods of RFC 9110 section 9.2.1, plus `QUERY`. */
const HTTP_READ: ReadonlySet<string> = new Set([
  "GET",
  "HEAD",
  "OPTIONS",
  "TRACE",
  "QUERY",
]);
const HTTP_WRITE: ReadonlySet<string> = new Set([
  "POST",
  "PUT",
  "PATCH",
  "DELETE",
]);

/** The HTTP method as shown: upper case when it is a known method, as received otherwise. */
export function normalizeHttpMethod(method: string): string {
  const upper = method.toUpperCase();
  return HTTP_READ.has(upper) || HTTP_WRITE.has(upper) || upper === "CONNECT"
    ? upper
    : method;
}

/** `GET`... read, `POST`... write; `CONNECT`, `_OTHER` and any other value are `unknown`. */
function accessOfHttpMethod(method: string | undefined): OperationAccess {
  if (method === undefined) return UNKNOWN;
  const upper = method.toUpperCase();
  if (HTTP_READ.has(upper)) return "read";
  return HTTP_WRITE.has(upper) ? "write" : UNKNOWN;
}

// The list of database verbs.
const DB_READ: ReadonlySet<string> = new Set([
  "SELECT",
  "FIND",
  "GET",
  "SCAN",
  "QUERY",
  "COUNT",
  "AGGREGATE",
]);
const DB_WRITE: ReadonlySet<string> = new Set([
  "INSERT",
  "UPDATE",
  "DELETE",
  "MERGE",
  "UPSERT",
  "REPLACE",
  "SET",
  "DEL",
  "TRUNCATE",
  "CREATE",
  "ALTER",
  "DROP",
]);

/**
 * The verb of a `db.operation.name`: the first word that is in the verb table (`BATCH INSERT`
 * gives `INSERT`), else the first word, upper case. Undefined for an empty value.
 */
export function dbVerb(operation: string | undefined): string | undefined {
  const words = (operation ?? "").trim().toUpperCase().split(/\s+/);
  const first = words[0];
  if (first === undefined || first === "") return undefined;
  return words.find((w) => DB_READ.has(w) || DB_WRITE.has(w)) ?? first;
}

/** Access of a database verb (as `dbVerb` returns it). */
function accessOfDbVerb(verb: string | undefined): OperationAccess {
  if (verb === undefined) return UNKNOWN;
  if (DB_READ.has(verb)) return "read";
  return DB_WRITE.has(verb) ? "write" : UNKNOWN;
}

/** MCP methods a client sends to a server that read, and the ones that write. */
const MCP_CLIENT_READ: ReadonlySet<string> = new Set([
  "resources/read",
  "resources/list",
  "resources/templates/list",
  "prompts/get",
  "prompts/list",
  "tools/list",
  "completion/complete",
  "initialize",
  "ping",
  "server/discover",
  "subscriptions/listen",
]);
const MCP_CLIENT_WRITE: ReadonlySet<string> = new Set([
  "resources/subscribe",
  "resources/unsubscribe",
  "logging/setLevel",
]);
/** MCP methods a server sends to a client that read. The ones that ask the client are `unknown`. */
const MCP_SERVER_READ: ReadonlySet<string> = new Set(["roots/list", "ping"]);

/** Access of an MCP method; `tools/call`, `notifications/*` and the requests to a client are `unknown`. */
function accessOfMcpMethod(method: string | undefined): OperationAccess {
  if (method === undefined) return UNKNOWN;
  if (MCP_CLIENT_READ.has(method) || MCP_SERVER_READ.has(method)) return "read";
  return MCP_CLIENT_WRITE.has(method) ? "write" : UNKNOWN;
}

/**
 * MCP methods of the protocol, grouped by turn in the UI. `server/discover` and `subscriptions/listen`
 * are in the 2026-07-28 schema (modelcontextprotocol repo, schema/draft/schema.ts).
 */
const MCP_PROTOCOL_METHODS: ReadonlySet<string> = new Set([
  "initialize",
  "ping",
  "logging/setLevel",
  "tools/list",
  "prompts/list",
  "resources/list",
  "resources/templates/list",
  "roots/list",
  "server/discover",
  "subscriptions/listen",
]);

/** True for an MCP protocol method: `notifications/*` and the list above. */
export function isMcpProtocolMethod(method: string | undefined): boolean {
  return (
    method !== undefined &&
    (MCP_PROTOCOL_METHODS.has(method) || method.startsWith("notifications/"))
  );
}

/** What decides the access of one operation. */
export interface AccessInput {
  protocol: Protocol;
  declared: DeclaredOperation | undefined;
  graphqlType: GraphqlType | undefined;
  /** HTTP method, database verb (see `dbVerb`) or MCP method, as the draft stores it. */
  method: string | undefined;
}

/** Access and what decided it, by precedence. */
export interface AccessResult {
  access: OperationAccess;
  basis: AccessBasis;
}

/** Access by the table of the protocol. */
function accessOfMethod(
  protocol: Protocol,
  method: string | undefined,
): OperationAccess {
  if (protocol === "http") return accessOfHttpMethod(method);
  return protocol === "db" ? accessOfDbVerb(method) : accessOfMcpMethod(method);
}

/**
 * Access of an operation: declared on its span, else GraphQL type, else method or verb, else
 * `unknown` (basis `none`). `basis` `method` is what the UI shows as "by method".
 */
export function deriveAccess(input: AccessInput): AccessResult {
  if (input.declared !== undefined) {
    return { access: accessOfDeclared(input.declared), basis: "declared" };
  }
  if (input.graphqlType !== undefined) {
    return {
      access: accessOfGraphqlType(input.graphqlType),
      basis: "graphql",
    };
  }
  const access = accessOfMethod(input.protocol, input.method);
  return { access, basis: access === UNKNOWN ? "none" : "method" };
}

/**
 * Access of a tool, from what its child calls did (`children`: the access of each child
 * operation, with `write` for every `data.write` under it). The declared operation of the tool is
 * checked, not obeyed: it counts only when there is nothing observed. `write` if any child writes;
 * else `read` if all read; with no child, `read` when the tool returned C7 records (it read them:
 * observed), else the declared one; else `unknown`.
 */
export function deriveToolAccess(
  children: readonly OperationAccess[],
  declared: DeclaredOperation | undefined,
  readRecords = false,
): OperationAccess {
  if (children.includes("write")) return "write";
  if (children.length === 0) {
    if (readRecords) return "read";
    return declared === undefined ? UNKNOWN : accessOfDeclared(declared);
  }
  return children.every((c) => c === "read") ? "read" : UNKNOWN;
}

/**
 * The tool declared an operation and what it did is something else: a declared `read` with
 * an observed `write`, or a declared `write`, `update` or `delete` with an observed `read`. An
 * `unknown` observation proves nothing.
 */
export function declaredMismatch(
  declared: DeclaredOperation | null,
  observed: OperationAccess | null,
): boolean {
  if (declared === null || observed === null || observed === UNKNOWN) {
    return false;
  }
  return accessOfDeclared(declared) !== observed;
}

// --- Targets and route templates ---

/** A target cut at the first `?` or `#`: the query and the fragment never go on. */
function stripQuery(target: string): string {
  const cut = target.search(/[?#]/);
  return cut < 0 ? target : target.slice(0, cut);
}

const NUMERIC = /^\d+$/;
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const LONG_HEX = /^[0-9a-f]{16,}$/i;
const BASE64URL = /^[A-Za-z0-9_-]{20,}$/;
const SLUG_ID_PIECE = /^[a-z0-9]{16,}$/;

/** True for a path segment that looks like an id. Revisable once real routes are seen. */
function isIdSegment(segment: string): boolean {
  if (NUMERIC.test(segment) || UUID.test(segment) || LONG_HEX.test(segment)) {
    return true;
  }
  // A base64url id mixes letters and digits. A lowercase slug with separators
  // (`release-notes-2024-q1-final`, `john_doe_1990`) is a name, unless one of its
  // pieces is itself a long id (TypeID `user_01h455vb4pex5vsknk084sn02q`).
  if (
    !BASE64URL.test(segment) ||
    !/\d/.test(segment) ||
    !/[A-Za-z]/.test(segment)
  ) {
    return false;
  }
  if (!/[-_]/.test(segment) || segment !== segment.toLowerCase()) return true;
  return segment
    .split(/[-_]/)
    .some(
      (piece) =>
        SLUG_ID_PIECE.test(piece) && /\d/.test(piece) && /[a-z]/.test(piece),
    );
}

/**
 * Route template derived from a real path: numeric, UUID, long hex and base64url segments become
 * `{id}`. A lowercase slug with `-` or `_` separators stays as it is unless a piece is a long id.
 */
export function deriveTemplate(path: string): string {
  return path
    .split("/")
    .map((s) => (isIdSegment(s) ? "{id}" : s))
    .join("/");
}

/**
 * Cuts userinfo from a URI the `URL` parser rejects: everything after the scheme separator (`://`,
 * or a leading `//`) up to the LAST `@` goes, wherever the first `/`, `?` or `#` of a malformed
 * value sits. It can cut more than the userinfo; it never leaves a password behind.
 */
function cutUserinfo(text: string): string {
  const sep = text.indexOf("://");
  let start = -1;
  if (sep >= 0) start = sep + 3;
  else if (text.startsWith("//")) start = 2;
  if (start < 0) return text;
  const rest = text.slice(start);
  return `${text.slice(0, start)}${rest.slice(rest.lastIndexOf("@") + 1)}`;
}

/**
 * A URL or MCP resource without userinfo, query or fragment. Parsed with `URL` when it can be (the
 * `file:` and `postgres:` forms too); otherwise cut by hand at the last `@` of the authority.
 */
export function safeTarget(text: string): string {
  const trimmed = text.trim();
  try {
    const url = new URL(trimmed);
    if (url.host !== "" || url.protocol === "file:") {
      url.username = "";
      url.password = "";
      url.search = "";
      url.hash = "";
      return url.href;
    }
  } catch {
    // Not an absolute URL: cut by hand below.
  }
  return stripQuery(cutUserinfo(trimmed));
}
