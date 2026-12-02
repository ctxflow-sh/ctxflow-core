/**
 * Operations of one trace after `dedup` (6-2 T6): the drafts of `otel-client` are united, tied to
 * the tool call (or the turn, or nothing) they ran in, and completed with what only the trace
 * tree knows. A pure function of the drafts and the span tree, like the rest of `dedup`.
 *
 * Rules:
 * 1. One operation per span (drafts of the same span are united).
 * 2. Nested spans of the same side, protocol, method and host are one call seen twice (double
 *    instrumentation): the outermost stays and lends the fields it lacks. Another protocol or
 *    method nested (a DB call in an HTTP call, a retry with another method) stays apart.
 * 3. An HTTP call that has a GraphQL span below it (nearest HTTP ancestor) takes its
 *    `graphql.operation.type` when the call has none of its own; the access is derived again by
 *    the precedence of D13 (a declared operation on the call itself still wins).
 * 4. An HTTP call whose nearest dialect ancestor is a GenAI inference or embeddings call is the
 *    transport of that call (R2): `modelTransport`, `llmCallRef` = that span.
 * 5. An MCP client and server span of the same method are one call (R3): the same explicit pair
 *    id, else the server descends from the client; both get one `pairId`. The server is named by
 *    the `service.name` of the server span, else the client address, else "Unknown server" (D19).
 * 6. Tool access (D17): see `withToolAccess`.
 * 7. Tool call: the nearest ancestor span that is a tool call (merged spans count as their final
 *    span). With a turn and no tool call the operation belongs to the turn only; with no turn it
 *    belongs to nothing (App calls, D11). Operations never create turns.
 */
import { mergeByKey } from "./evidence";
import { UNKNOWN_MCP_SERVER } from "./values";
import {
  deriveAccess,
  deriveToolAccess,
  type OperationAccess,
} from "../../shared/operation-access";
import type { SpanIndex } from "./trace-index";
import type { OperationDraft, ResolvedOperation, ToolCallDraft } from "./types";

/** What `dedup` knows about the tool calls of the trace. */
export interface OperationContext {
  /** The trace has a turn: only then an operation can belong to a tool call. */
  hasTurn: boolean;
  /** Final span of the tool call that `spanId` is (or was merged into); undefined for any other span. */
  toolSpanOf(spanId: string): string | undefined;
}

type GraphqlType = NonNullable<OperationDraft["graphqlType"]>;

/** Key of "the same call seen twice": same side, protocol, method and host. */
const nestKey = (o: OperationDraft): string =>
  [o.side, o.protocol, o.operation ?? "", o.host ?? ""].join("\u0000");

const byStart = (a: OperationDraft, b: OperationDraft): number =>
  a.startedAt.getTime() - b.startedAt.getTime() ||
  a.spanRef.localeCompare(b.spanRef);

/** Fields an outer call lacks and its nested twin has. */
function lend(outer: OperationDraft, inner: OperationDraft): OperationDraft {
  const out: OperationDraft = { ...outer };
  if (out.statusCode === undefined && inner.statusCode !== undefined)
    out.statusCode = inner.statusCode;
  if (out.target === undefined && inner.target !== undefined) {
    out.target = inner.target;
    out.templateDerived = inner.templateDerived;
    if (inner.targetTemplate !== undefined)
      out.targetTemplate = inner.targetTemplate;
  }
  if (out.system === undefined && inner.system !== undefined)
    out.system = inner.system;
  if (out.port === undefined && inner.port !== undefined) out.port = inner.port;
  if (out.pairId === undefined && inner.pairId !== undefined)
    out.pairId = inner.pairId;
  out.prov = {
    ...out.prov,
    evidenceSeqs: [
      ...new Set([...out.prov.evidenceSeqs, ...inner.prov.evidenceSeqs]),
    ].sort((a, b) => a - b),
  };
  return out;
}

/** Span id of the outermost ancestor operation of the same key, if any. */
function outermostTwin(
  op: OperationDraft,
  bySpan: ReadonlyMap<string, OperationDraft>,
  index: SpanIndex,
): string | undefined {
  const key = nestKey(op);
  return index
    .ancestors(op.spanRef)
    .filter((a) => {
      const cand = bySpan.get(a);
      return cand !== undefined && nestKey(cand) === key;
    })
    .at(-1);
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
    if (target !== undefined) kept.set(outer, lend(target, op));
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
    if (type === undefined) continue;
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
      const serverName = s.serviceName ?? c.serverName ?? UNKNOWN_MCP_SERVER;
      out.set(c.spanRef, { pairId, serverName });
      out.set(s.spanRef, { pairId, serverName });
    }
    for (const o of group) {
      if (out.has(o.spanRef)) continue;
      out.set(o.spanRef, {
        ...(o.pairId === undefined ? {} : { pairId: o.pairId }),
        serverName: o.serverName ?? UNKNOWN_MCP_SERVER,
      });
    }
  }
  return out;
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
  return ops.sort(byStart).map((op): ResolvedOperation => {
    const pair = pairs.get(op.spanRef);
    const resolved: ResolvedOperation = { ...op, modelTransport: false };
    if (pair !== undefined) {
      if (pair.pairId === undefined) delete resolved.pairId;
      else resolved.pairId = pair.pairId;
      resolved.serverName = pair.serverName;
    }
    if (op.protocol === "http") {
      const dialect = index.findAncestor(
        op.spanRef,
        (a) => index.info(a)?.dialect !== undefined,
      );
      if (dialect !== undefined && index.info(dialect)?.dialect === "model") {
        resolved.modelTransport = true;
        resolved.llmCallRef = dialect;
      }
    }
    if (context.hasTurn) {
      const tool = index.findAncestor(
        op.spanRef,
        (a) => context.toolSpanOf(a) !== undefined,
      );
      const toolSpan =
        tool === undefined ? undefined : context.toolSpanOf(tool);
      if (toolSpan !== undefined) resolved.toolSpanRef = toolSpan;
    }
    return resolved;
  });
}

/**
 * Tool calls with their observed `access` and shared declared operation (6-2, D17). The children
 * of a tool are the operations that ran in it (model transport left out: it is the model's call,
 * not the tool's) and `extraChildren`, the access of what else the tool did (a `data.write`),
 * by tool span. The two sides of a paired call are one call: they share the children and the
 * declared operation. Declared never overrides observed (`deriveToolAccess`).
 */
export function withToolAccess(
  calls: readonly ToolCallDraft[],
  operations: readonly ResolvedOperation[],
  extraChildren: ReadonlyMap<string, readonly OperationAccess[]> = new Map(),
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
    if (op.toolSpanRef !== undefined && !op.modelTransport) {
      add(op.toolSpanRef, op.access);
    }
  }
  for (const [span, list] of extraChildren) for (const a of list) add(span, a);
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
  return calls.map((c) => {
    const group = groupOf(c);
    const own = declared.get(group);
    return {
      ...c,
      access: deriveToolAccess(children.get(group) ?? [], own),
      ...(own === undefined ? {} : { declaredOperation: own }),
    };
  });
}
