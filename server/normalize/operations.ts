/**
 * Operations of one trace after `dedup` (6-2 T6): the drafts of `otel-client` are united, tied to
 * the tool call (or the turn, or nothing) they ran in, and completed with what only the trace
 * tree knows. A pure function of the drafts and the span tree, like the rest of `dedup`.
 *
 * Rules:
 * 1. One operation per span (drafts of the same span are united).
 * 2. Nested spans of the same service, side, protocol, method, host and target (both without a
 *    target counts as the same) are one call seen twice (double instrumentation) only when nothing but INTERNAL
 *    spans lies between them: the outermost stays and lends the fields it lacks. A gateway that
 *    receives a call and makes another one of the same shape is two calls; so is another protocol
 *    or method nested (a DB call in an HTTP call, a retry with another method).
 * 3. An HTTP call that has a GraphQL span below it (nearest HTTP ancestor) takes its
 *    `graphql.operation.type` when the call has none of its own; the access is derived again by
 *    the precedence of D13 (a declared operation on the call itself still wins).
 * 4. An HTTP call whose nearest dialect ancestor is a GenAI inference or embeddings call is the
 *    transport of that call (R2): `modelTransport`, `llmCallRef` = that span. One whose nearest
 *    dialect ancestor is the client side of an MCP call is its JSON-RPC transport: `mcpTransport`,
 *    `llmCallRef` = the MCP call's span (its tool call span for a `tools/call`).
 *    The session traffic of the same MCP server has no MCP call span above it (the `initialized`
 *    notification, the event stream `GET`, the closing `DELETE`): an HTTP call to an endpoint
 *    (host, port and route) where this trace shows a transport above is the transport too, never
 *    a read or write of the tool it ran in. It is held under its tool call, else it is a group of
 *    its own.
 * 5. An MCP client and server span of the same method are one call (R3): the same explicit pair
 *    id, else the server descends from the client; both get one `pairId`. The server is named by
 *    the `service.name` of the server span, else the client address, else "Unknown server" (D19).
 * 6. Tool access (D17): see `withToolAccess`.
 * 7. Tool call: the nearest ancestor span that is a tool call (merged spans count as their final
 *    span). With a turn and no tool call the operation belongs to the turn only; with no turn it
 *    belongs to nothing (App calls, D11). Operations never create turns. The turn is its tool
 *    call's, else the one above it (`dedup`, rule 8); the step is the one the span runs in.
 */
import { mergeByKey } from "./evidence";
import { SERVER_TO_CLIENT_METHODS } from "./adapters/otel-client";
import { UNKNOWN_MCP_SERVER } from "../trace/values";
import {
  deriveAccess,
  deriveToolAccess,
  type OperationAccess,
} from "../../shared/operation-access";
import type { SpanIndex } from "./trace-index";
import type { OperationDraft, ResolvedOperation, ToolCallDraft } from "../trace/types";

/** What `dedup` knows about the tool calls of the trace. */
export interface OperationContext {
  /** Root span of the turn a span belongs to; undefined when it has none (7-2b: a step scope with no agent above it). */
  turnOf(spanId: string): string | undefined;
  /** Step span the span runs in; undefined outside any step. */
  stepOf(spanId: string): string | undefined;
  /** Nearest step with an agent of its own above the span (itself included); a tool call outside it is not the span's tool. */
  agentScopeOf(spanId: string): string | undefined;
  /** Final span of the tool call that `spanId` is (or was merged into); undefined for any other span. */
  toolSpanOf(spanId: string): string | undefined;
}

type GraphqlType = NonNullable<OperationDraft["graphqlType"]>;

/** Key of "the same call seen twice": same side, protocol, method and host. */
const nestKey = (o: OperationDraft): string =>
  [o.side, o.protocol, o.operation ?? "", o.host ?? ""].join("\u0000");

/** One call seen twice: same service, key and target (both absent counts); no wildcard, so the relation is transitive. */
const sameCall = (a: OperationDraft, b: OperationDraft): boolean =>
  nestKey(a) === nestKey(b) &&
  a.serviceName === b.serviceName &&
  a.target === b.target;

const byStart = (a: OperationDraft, b: OperationDraft): number =>
  a.startedAt.getTime() - b.startedAt.getTime() ||
  a.spanRef.localeCompare(b.spanRef);

/** Fields an outer call takes from its nested twin when it has none of its own. */
const LENT_KEYS = [
  "statusCode",
  "system",
  "port",
  "pairId",
  "declaredOperation",
  "graphqlType",
] as const;

/** Fields an outer call lacks and its nested twin has. */
function lend(outer: OperationDraft, inner: OperationDraft): OperationDraft {
  const out: OperationDraft = { ...outer };
  Object.assign(
    out,
    Object.fromEntries(
      LENT_KEYS.filter(
        (k) => out[k] === undefined && inner[k] !== undefined,
      ).map((k) => [k, inner[k]]),
    ),
  );
  // The status is the outer call's own: an inner retry that failed does not fail it (I11).
  out.prov = {
    ...out.prov,
    evidenceSeqs: [
      ...new Set([...out.prov.evidenceSeqs, ...inner.prov.evidenceSeqs]),
    ].sort((a, b) => a - b),
  };
  // What the outer call lent changes what decides its access (D13): derive it again.
  const { access, basis } = deriveAccess({
    protocol: out.protocol,
    declared: out.declaredOperation,
    graphqlType: out.graphqlType,
    method: out.operation,
  });
  out.access = access;
  out.accessBasis = basis;
  return out;
}

/** True for a span that may lie between a call and its twin: an INTERNAL (or unspecified) span that is no operation. */
function isTransparent(
  spanId: string,
  bySpan: ReadonlyMap<string, OperationDraft>,
  index: SpanIndex,
): boolean {
  if (bySpan.has(spanId)) return false;
  const kind = index.info(spanId)?.kind;
  return kind === undefined || kind === 0 || kind === 1;
}

/**
 * Span id of the outermost ancestor operation that is the same call as `op`, reached through
 * INTERNAL spans and other twins only: a SERVER span or another operation in between ends the walk.
 */
function outermostTwin(
  op: OperationDraft,
  bySpan: ReadonlyMap<string, OperationDraft>,
  index: SpanIndex,
): string | undefined {
  let found: string | undefined;
  for (const a of index.ancestors(op.spanRef)) {
    const cand = bySpan.get(a);
    if (cand !== undefined && sameCall(cand, op)) found = a;
    else if (!isTransparent(a, bySpan, index)) break;
  }
  return found;
}

/** Rule 2: nested twins are folded into the outermost span. */
function foldNested(
  ops: readonly OperationDraft[],
  index: SpanIndex,
): OperationDraft[] {
  const bySpan = new Map(ops.map((o) => [o.spanRef, o]));
  const kept = new Map<string, OperationDraft>();
  const nested: [string, OperationDraft][] = [];
  for (const op of ops) {
    const outer = outermostTwin(op, bySpan, index);
    if (outer === undefined) kept.set(op.spanRef, op);
    else nested.push([outer, op]);
  }
  for (const [outer, op] of nested) {
    const target = kept.get(outer);
    // Never drop a call silently: one whose outer twin is not kept stays on its own.
    if (target === undefined) kept.set(op.spanRef, op);
    else kept.set(outer, lend(target, op));
  }
  return [...kept.values()];
}

/** A mutation wins over a query, a query over a subscription. */
function strongestGraphql(types: ReadonlySet<GraphqlType>): GraphqlType {
  if (types.has("mutation")) return "mutation";
  return types.has("query") ? "query" : "subscription";
}

/** Rule 3: the GraphQL type of the spans below an HTTP call (a mutation wins over a query). */
function applyGraphql(
  ops: readonly OperationDraft[],
  index: SpanIndex,
): OperationDraft[] {
  const http = new Map(
    ops.filter((o) => o.protocol === "http").map((o) => [o.spanRef, o]),
  );
  if (http.size === 0) return [...ops];
  const found = new Map<string, Set<GraphqlType>>();
  for (const spanId of index.spanIds()) {
    const type = index.info(spanId)?.graphqlType;
    // An HTTP call's own type is read by the adapter; lifting it would give it to its ancestor.
    if (type === undefined || http.has(spanId)) continue;
    const owner = index.findAncestor(spanId, (a) => http.has(a));
    if (owner === undefined) continue;
    const set = found.get(owner) ?? new Set<GraphqlType>();
    set.add(type);
    found.set(owner, set);
  }
  return ops.map((o) => {
    const types = found.get(o.spanRef);
    if (types === undefined || o.graphqlType !== undefined) return o;
    const type = strongestGraphql(types);
    const { access, basis } = deriveAccess({
      protocol: o.protocol,
      declared: o.declaredOperation,
      graphqlType: type,
      method: o.operation,
    });
    return { ...o, graphqlType: type, access, accessBasis: basis };
  });
}

interface McpPairInfo {
  pairId?: string;
  serverName: string;
}

/** Client and server calls of one method that are one call: the same explicit id, else by the tree. */
function pairOfMethod(
  clients: readonly OperationDraft[],
  servers: readonly OperationDraft[],
  index: SpanIndex,
): [OperationDraft, OperationDraft][] {
  const clientBySpan = new Map(clients.map((c) => [c.spanRef, c]));
  const used = new Set<string>();
  const pairs: [OperationDraft, OperationDraft][] = [];
  const open: OperationDraft[] = [];
  for (const s of servers) {
    const twin =
      s.pairId === undefined
        ? undefined
        : clients.find((c) => !used.has(c.spanRef) && c.pairId === s.pairId);
    if (twin === undefined) {
      open.push(s);
      continue;
    }
    used.add(twin.spanRef);
    pairs.push([twin, s]);
  }
  for (const s of open) {
    const ancestor = index.findAncestor(s.spanRef, (x) => {
      const c = clientBySpan.get(x);
      return (
        c !== undefined &&
        !used.has(x) &&
        (c.pairId === undefined ||
          s.pairId === undefined ||
          c.pairId === s.pairId)
      );
    });
    const c = ancestor === undefined ? undefined : clientBySpan.get(ancestor);
    if (c === undefined) continue;
    used.add(c.spanRef);
    pairs.push([c, s]);
  }
  return pairs;
}

/** Rule 5: pair id and server name of the MCP calls. */
function pairMcp(
  ops: readonly OperationDraft[],
  index: SpanIndex,
): Map<string, McpPairInfo> {
  const out = new Map<string, McpPairInfo>();
  const mcp = ops.filter((o) => o.protocol === "mcp");
  const methods = [...new Set(mcp.map((o) => o.operation ?? ""))].sort();
  for (const method of methods) {
    const group = mcp.filter((o) => (o.operation ?? "") === method);
    const clients = group.filter((o) => o.side === "client").sort(byStart);
    const servers = group.filter((o) => o.side === "server").sort(byStart);
    for (const [c, s] of pairOfMethod(clients, servers, index)) {
      const pairId = c.pairId ?? s.pairId ?? `span:${c.spanRef}`;
      // A request the server makes to the client (sampling, elicitation, roots): the process that
      // sends it is the MCP server, and its span is the CLIENT one (I1).
      const serverName =
        (SERVER_TO_CLIENT_METHODS.has(method)
          ? (c.serviceName ?? s.serviceName ?? c.serverName)
          : (s.serviceName ?? c.serverName)) ?? UNKNOWN_MCP_SERVER;
      out.set(c.spanRef, { pairId, serverName });
      out.set(s.spanRef, { pairId, serverName });
    }
    for (const o of group) {
      if (out.has(o.spanRef)) continue;
      // Unpaired: no pair id, so "unpaired" is a null `pair_id` (I3).
      out.set(o.spanRef, { serverName: o.serverName ?? UNKNOWN_MCP_SERVER });
    }
  }
  return out;
}

/** Rule 4: the call an HTTP operation is the transport of, when its nearest dialect ancestor is a model call or the client side of an MCP call. */
function transportOf(
  op: OperationDraft,
  index: SpanIndex,
  context: OperationContext,
): Partial<ResolvedOperation> {
  const dialect = index.findAncestor(
    op.spanRef,
    (a) => index.info(a)?.dialect !== undefined,
  );
  const kind = dialect === undefined ? undefined : index.info(dialect)?.dialect;
  if (dialect === undefined) return {};
  if (kind === "model") return { modelTransport: true, llmCallRef: dialect };
  return kind === "mcp"
    ? { mcpTransport: true, llmCallRef: context.toolSpanOf(dialect) ?? dialect }
    : {};
}

/** Endpoint of an HTTP call: host, port and route; undefined when the call has no host or no route (nothing to match). */
function endpointOf(op: ResolvedOperation): string | undefined {
  const route = op.targetTemplate ?? op.target;
  if (op.host === undefined || route === undefined) return undefined;
  return [op.host, op.port ?? "", route].join("\u0000");
}

/**
 * Rule 4, session traffic: an HTTP call to an endpoint that carries MCP calls in this trace is
 * transport too, though no MCP call span is above it. Held under its tool call, if it has one.
 */
function foldSessionTransport(ops: readonly ResolvedOperation[]): void {
  const endpoints = new Set(
    ops.flatMap((o) => {
      const endpoint = o.mcpTransport ? endpointOf(o) : undefined;
      return endpoint === undefined ? [] : [endpoint];
    }),
  );
  if (endpoints.size === 0) return;
  for (const op of ops) {
    if (op.protocol !== "http" || op.modelTransport || op.mcpTransport) {
      continue;
    }
    const endpoint = endpointOf(op);
    if (endpoint === undefined || !endpoints.has(endpoint)) continue;
    op.mcpTransport = true;
    if (op.toolSpanRef !== undefined) op.llmCallRef = op.toolSpanRef;
  }
}

/** The operations of one trace (see the file header), ordered by start time. */
export function resolveOperations(
  drafts: readonly OperationDraft[],
  index: SpanIndex,
  context: OperationContext,
): ResolvedOperation[] {
  const unique = mergeByKey([...drafts].sort(byStart), (d) => d.spanRef);
  const ops = applyGraphql(foldNested(unique, index), index);
  const pairs = pairMcp(ops, index);
  const resolvedOps = ops.sort(byStart).map((op): ResolvedOperation => {
    const pair = pairs.get(op.spanRef);
    const resolved: ResolvedOperation = {
      ...op,
      modelTransport: false,
      mcpTransport: false,
    };
    if (pair !== undefined) {
      if (pair.pairId === undefined) delete resolved.pairId;
      else resolved.pairId = pair.pairId;
      resolved.serverName = pair.serverName;
    }
    if (op.protocol === "http") {
      Object.assign(resolved, transportOf(op, index, context));
    }
    // A tool call exists only inside a turn, so a span outside every turn finds none.
    const tool = index.findAncestor(
      op.spanRef,
      (a) => context.toolSpanOf(a) !== undefined,
    );
    // A tool above an agent scope is not the tool of what runs in it.
    const toolSpan =
      tool === undefined ||
      context.agentScopeOf(tool) !== context.agentScopeOf(op.spanRef)
        ? undefined
        : context.toolSpanOf(tool);
    if (toolSpan !== undefined) resolved.toolSpanRef = toolSpan;
    // Its tool's turn, else the turn above it, else none (App calls).
    const turn = context.turnOf(toolSpan ?? op.spanRef);
    if (turn !== undefined) resolved.turnSpanRef = turn;
    const step = context.stepOf(op.spanRef);
    if (step !== undefined) resolved.stepSpanRef = step;
    return resolved;
  });
  foldSessionTransport(resolvedOps);
  return resolvedOps;
}

/** Tool groups nested in each tool group (a sub-tool, a nested `tools/call`), from the tool span to the span around it. */
function subToolGroups(
  parentOf: ReadonlyMap<string, string>,
  groupBySpan: ReadonlyMap<string, string>,
): Map<string, Set<string>> {
  const out = new Map<string, Set<string>>();
  for (const [span, parent] of parentOf) {
    const [group, around] = [groupBySpan.get(span), groupBySpan.get(parent)];
    if (group === undefined || around === undefined || group === around) {
      continue;
    }
    out.set(around, (out.get(around) ?? new Set()).add(group));
  }
  return out;
}

/**
 * Tool calls with their observed `access` (6-2, D17). The children of a tool are the operations
 * that ran in it (the model and MCP transport and the protocol calls left out: they are not what
 * the tool did), `extraChildren`, the access of what else the tool did (a `data.write`), by tool
 * span, and the tools nested in it (`parentOf`: tool span to the span of the tool around it): a
 * sub-tool counts as a child, never hidden. The two sides of a paired call are one call and share
 * the access; each side keeps its own declared operation. Declared never overrides observed
 * (`deriveToolAccess`). `recordReaders` are the tool spans that returned C7 records.
 */
export function withToolAccess(
  calls: readonly ToolCallDraft[],
  operations: readonly ResolvedOperation[],
  extraChildren: ReadonlyMap<string, readonly OperationAccess[]> = new Map(),
  recordReaders: ReadonlySet<string> = new Set(),
  parentOf: ReadonlyMap<string, string> = new Map(),
): ToolCallDraft[] {
  const groupOf = (c: ToolCallDraft): string => c.pairId ?? `span:${c.spanRef}`;
  const groupBySpan = new Map(calls.map((c) => [c.spanRef, groupOf(c)]));
  const children = new Map<string, OperationAccess[]>();
  const add = (span: string, access: OperationAccess): void => {
    const group = groupBySpan.get(span);
    if (group === undefined) return;
    const list = children.get(group) ?? [];
    list.push(access);
    children.set(group, list);
  };
  for (const op of operations) {
    const transport = op.modelTransport || op.mcpTransport || op.protocolCall;
    if (op.toolSpanRef !== undefined && !transport) {
      add(op.toolSpanRef, op.access);
    }
  }
  for (const [span, list] of extraChildren) for (const a of list) add(span, a);
  const subTools = subToolGroups(parentOf, groupBySpan);
  const declared = new Map<
    string,
    NonNullable<ToolCallDraft["declaredOperation"]>
  >();
  for (const c of calls) {
    const group = groupOf(c);
    if (c.declaredOperation !== undefined && !declared.has(group)) {
      declared.set(group, c.declaredOperation);
    }
  }
  const readers = new Set(
    calls.filter((c) => recordReaders.has(c.spanRef)).map(groupOf),
  );
  const memo = new Map<string, OperationAccess>();
  const accessOfGroup = (
    group: string,
    path: ReadonlySet<string>,
  ): OperationAccess => {
    const known = memo.get(group);
    if (known !== undefined) return known;
    const nested = [...(subTools.get(group) ?? [])]
      .filter((g) => !path.has(g))
      .map((g) => accessOfGroup(g, new Set([...path, group])));
    const result = deriveToolAccess(
      [...(children.get(group) ?? []), ...nested],
      declared.get(group),
      readers.has(group),
    );
    memo.set(group, result);
    return result;
  };
  return calls.map((c) => ({
    ...c,
    access: accessOfGroup(groupOf(c), new Set()),
  }));
}
