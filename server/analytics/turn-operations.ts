/**
 * The calls of one turn: the operations (HTTP, database, MCP) under each tool call, the records the
 * tools wrote (`data.write`), the calls outside any tool, the MCP protocol calls and the transport
 * of the model calls. The tool and operation parts read `span` (the latest version of every span of
 * the turn's trace, put in the turn by `labelTrace`); the writes and the steps still come from
 * their own tables. Pure assembly (`assembleTurnCalls`) apart from the reads. Never carries content
 * (AC12): the columns hold none.
 */
import { and, asc, eq, sql } from "drizzle-orm";
import type {
  CallActivity,
  ModelTransport,
  OperationView,
  ProtocolCalls,
  RecordWriteView,
  StepSummary,
  WriteStepView,
} from "#shared/call-operations";
import type { SpanLink } from "#shared/trace-read";
import {
  ACCESS_BASIS_VALUES,
  ACCESS_VALUES,
  declaredMismatch,
  deriveToolAccess,
  parseDeclaredOperation,
  type DeclaredOperation,
  type OperationAccess,
} from "#shared/operation-access";
import { span, sourceEvent, step } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { spanLinkOf } from "../trace/refs";
import { RETRIEVAL_SPAN } from "../semconv/generated";
import { inChain } from "./slice";
import type { LabeledTrace } from "./trace-labels";

/** A row of `span`: the source of every operation and tool call. */
export type SpanRow = typeof span.$inferSelect;

/**
 * An operation (HTTP, database or MCP call, made or served) as the views show it. `traceRef` and
 * `spanRef` hold the raw trace and span ids (they feed `spanLinkOf`), `id` is the `span` row id.
 */
export interface OperationRow {
  id: number;
  environmentId: string;
  traceRef: string;
  spanRef: string;
  serviceName: string | null;
  pairId: string | null;
  side: "client" | "server";
  protocol: "http" | "db" | "mcp";
  operation: string | null;
  scheme: string | null;
  host: string | null;
  port: number | null;
  target: string | null;
  targetTemplate: string | null;
  templateDerived: boolean;
  system: string | null;
  serverName: string | null;
  statusCode: number | null;
  status: "ok" | "error" | null;
  declaredOperation: DeclaredOperation | null;
  access: OperationAccess;
  accessBasis: (typeof ACCESS_BASIS_VALUES)[number];
  protocolCall: boolean;
  startedAt: Date;
  endedAt: Date | null;
}

/** An operation of a turn, with where it ran: under a tool call, as the transport of a model or MCP call. */
export interface TurnOperationRow extends OperationRow {
  /** Span id of the tool call it ran in; null outside a tool. */
  toolSpanRef: string | null;
  modelTransport: boolean;
  mcpTransport: boolean;
  /** Span id of the call this row is the transport of. */
  llmCallRef: string | null;
}

/** The time of a `span` timestamp as Postgres prints it (`2027-01-15 08:00:01.8+00`). */
export function parseSpanTime(text: string): Date {
  return new Date(text.replace(" ", "T").replace(/([+-]\d\d)$/, "$1:00"));
}

/** The operation a span makes or serves, or null when the span is none (or has no start). */
export function operationRowOf(
  environmentId: string,
  s: SpanRow,
): OperationRow | null {
  const protocol = (["http", "db", "mcp"] as const).find(
    (p) => p === s.appProtocol,
  );
  if (protocol === undefined) return null;
  const started =
    s.startedAt === null ? s.receivedAt : parseSpanTime(s.startedAt);
  return {
    id: s.id,
    environmentId,
    traceRef: s.traceId,
    spanRef: s.spanId,
    serviceName: s.serviceName,
    pairId: s.pairId,
    side: s.appSide === "server" ? "server" : "client",
    protocol,
    operation: s.appOperation,
    scheme: s.appScheme,
    host: s.appHost,
    port: s.appPort,
    target: s.appTarget,
    targetTemplate: s.appTargetTemplate,
    templateDerived: s.appTemplateDerived ?? false,
    system: s.appSystem,
    serverName: s.appServer,
    statusCode: s.appStatusCode,
    status:
      s.appStatus === "ok" || s.appStatus === "error" ? s.appStatus : null,
    declaredOperation:
      parseDeclaredOperation(s.appDeclaredOp ?? undefined) ?? null,
    access: ACCESS_VALUES.find((a) => a === s.appAccess) ?? "unknown",
    accessBasis:
      ACCESS_BASIS_VALUES.find((b) => b === s.appAccessBasis) ?? "none",
    protocolCall: s.appProtocolCall ?? false,
    startedAt: started,
    endedAt: s.endedAt === null ? null : parseSpanTime(s.endedAt),
  };
}

/** The step spans of the turn's trace that place a record write: its ancestors and its children. */
export interface TraceStepRow {
  spanRef: string;
  parentSpanRef: string | null;
  name: string;
  status: "ok" | "failed";
  attempt: number | null;
  startedAt: Date;
  endedAt: Date | null;
}

/** Where the turn sits, for the steps around a write: its trace and the step it runs in. */
export interface TurnPlace {
  environmentId: string;
  traceId: string;
  /** The step the turn runs in: steps at or above it are above the turn, not around its writes. */
  stepSpanRef: string | null;
}

/** A record a `data.write` of the turn's trace reported, with the span of the tool it ran in. */
export interface RecordWriteRow {
  sourceId: string;
  /** The declared data source and the record id, as the event stored them (either may hold a `/`). */
  dataSource: string | null;
  recordId: string | null;
  version: string | null;
  writer: string;
  observedAt: string;
  /** Span of the `data.write` that reported it; null when the event carries none. */
  spanRef: string | null;
  /** Final span of the tool call; null: the write ran outside a tool. */
  toolSpanRef: string | null;
}

/** One tool span of a turn, as the turn page lists it. A client and a server row of one call are two. */
export interface TurnToolCall {
  /** The span id of the call. */
  id: string;
  spanRef: string;
  span: SpanLink;
  toolName: string;
  side: string;
  kind: string | null;
  /** A tool call by the one definition (kind `tool`, or a retrieval with a name of its own). */
  tool: boolean;
  status: string | null;
  pairId: string | null;
  remote: boolean;
  startedAt: string | null;
  endedAt: string | null;
  serverName: string | null;
  /** What the call did, observed in the operations inside it and its `data.write`; shared by the two rows of a call. */
  access: OperationAccess;
  declaredOperation: DeclaredOperation | null;
  declaredMismatch: boolean;
  activity: CallActivity;
}

/** What `readTurnCalls` returns: the tool calls of a turn with their activity, and what ran outside them. */
export interface TurnCallsRead {
  calls: TurnToolCall[];
  outsideTool: CallActivity;
  protocolCalls: ProtocolCalls;
  modelTransport: ModelTransport[];
}

const isToolRow = (s: SpanRow): boolean =>
  s.toolKind === "tool" ||
  (s.toolKind === "retrieval" && s.toolName !== RETRIEVAL_SPAN);

const microsOf = (text: string | null): number | null =>
  text === null ? null : parseSpanTime(text).getTime();

/** True when `inner` lies inside `outer` in time (both ends known). */
function contains(outer: SpanRow, inner: SpanRow): boolean {
  const [os, oe, is, ie] = [
    microsOf(outer.startedAt),
    microsOf(outer.endedAt),
    microsOf(inner.startedAt),
    microsOf(inner.endedAt),
  ];
  return (
    os !== null &&
    oe !== null &&
    is !== null &&
    ie !== null &&
    os <= is &&
    oe >= ie
  );
}

/**
 * The tool calls of one turn and what ran in them, from the spans of its trace.
 *
 * `trace` is the labelled trace (`labelTraces`) and `turnSpanId` the turn span: a span is in the
 * turn when `labelTrace` says so. The latest version of every span of the trace is read once (one
 * trace, so no window). The client and server rows of one call share their `access`: rows with the
 * same `pair_id` are one call, and a server row with no pair id joins the innermost client row of
 * the same name that contains it in time (the rule of the tool reads of `actions.ts`). An operation
 * runs in its nearest tool ancestor; an HTTP call under a model or MCP call span is its transport.
 */
export async function readTurnCalls(
  tx: TenantTx,
  chain: LedgerContext,
  trace: LabeledTrace,
  turnSpanId: string,
  stepSpanRef: string | null,
): Promise<TurnCallsRead> {
  const traceId = trace.traceId;
  const [rows, writes, steps] = await Promise.all([
    tx
      .select()
      .from(span)
      .where(
        and(
          ...inChain(span, chain),
          eq(span.traceId, traceId),
          sql`not exists (select 1 from span n where n.tenant_id = ${span.tenantId} and n.project_id = ${span.projectId} and n.environment_id = ${span.environmentId} and n.trace_id = ${span.traceId} and n.span_id = ${span.spanId} and n.seq > ${span.seq})`,
        ),
      ),
    // `data.write` events of the trace: the turn is the trace's, so every write shows in it.
    tx
      .select({
        sourceId: sourceEvent.sourceId,
        dataSource: sourceEvent.dataSource,
        recordId: sourceEvent.recordId,
        version: sourceEvent.version,
        writer: sourceEvent.sourceName,
        observedAt: sql<string>`${sourceEvent.observedAt}::timestamptz::text`,
        spanRef: sourceEvent.spanRef,
        toolSpanRef: sourceEvent.toolSpanRef,
      })
      .from(sourceEvent)
      .where(
        and(
          ...inChain(sourceEvent, chain),
          eq(sourceEvent.traceRef, traceId),
          eq(sourceEvent.kind, "record"),
        ),
      )
      .orderBy(asc(sourceEvent.observedAt), asc(sourceEvent.id)),
    // The steps of the same trace, in one read for every write of the turn (no query per write).
    tx
      .select({
        spanRef: step.spanRef,
        parentSpanRef: step.parentSpanRef,
        name: step.name,
        status: step.status,
        attempt: step.attempt,
        startedAt: step.startedAt,
        endedAt: step.endedAt,
      })
      .from(step)
      .where(and(...inChain(step, chain), eq(step.traceRef, traceId)))
      .orderBy(asc(step.startedAt), asc(step.id)),
  ]);
  const byId = new Map(rows.map((r) => [r.spanId, r]));
  const inTurn = (r: SpanRow): boolean =>
    trace.labels.spans.get(r.spanId)?.turn.value === turnSpanId;
  /** The first ancestor of `r` (itself excluded) for which `pick` holds. */
  const ancestor = (
    r: SpanRow,
    pick: (a: SpanRow) => boolean,
  ): SpanRow | undefined => {
    const seen = new Set<string>([r.spanId]);
    let cursor = r.parentSpanId === null ? undefined : byId.get(r.parentSpanId);
    while (cursor !== undefined && !seen.has(cursor.spanId)) {
      if (pick(cursor)) return cursor;
      seen.add(cursor.spanId);
      cursor =
        cursor.parentSpanId === null
          ? undefined
          : byId.get(cursor.parentSpanId);
    }
    return undefined;
  };

  const tools = rows.filter((r) => r.toolKind !== null && inTurn(r));
  const toolIds = new Set(tools.map((t) => t.spanId));
  // The call of each tool row: its pair id, else the client row that holds a server row.
  const clients = tools.filter(
    (t) => t.toolSide === "client" && t.pairId === null,
  );
  const groupOf = (t: SpanRow): string => {
    if (t.pairId !== null) return `pair:${t.pairId}`;
    if (t.toolSide === "server") {
      const holder = clients
        .filter((c) => c.toolName === t.toolName && c !== t && contains(c, t))
        .sort(
          (x, y) => (microsOf(y.startedAt) ?? 0) - (microsOf(x.startedAt) ?? 0),
        )[0];
      if (holder !== undefined) return `span:${holder.spanId}`;
    }
    return `span:${t.spanId}`;
  };
  const groupByTool = new Map(tools.map((t) => [t.spanId, groupOf(t)]));

  const operations: TurnOperationRow[] = rows.flatMap((r) => {
    if (!inTurn(r) || r.appProtocol === null) return [];
    const base = operationRowOf(chain.environmentId, r);
    if (base === null) return [];
    const toolSpan = ancestor(r, (a) => toolIds.has(a.spanId));
    const carrier =
      base.protocol === "http"
        ? ancestor(
            r,
            (a) =>
              a.transportDialect === "model" || a.transportDialect === "mcp",
          )
        : undefined;
    return [
      {
        ...base,
        toolSpanRef: toolSpan?.spanId ?? null,
        modelTransport: carrier?.transportDialect === "model",
        mcpTransport: carrier?.transportDialect === "mcp",
        llmCallRef: carrier?.spanId ?? null,
      },
    ];
  });

  // What each call did: its operations (not transport, not protocol calls, the client row of a pair)
  // and the records written under it.
  const children = new Map<string, OperationAccess[]>();
  const addChild = (toolSpanId: string | null, access: OperationAccess) => {
    const group = toolSpanId === null ? undefined : groupByTool.get(toolSpanId);
    if (group === undefined) return;
    children.set(group, [...(children.get(group) ?? []), access]);
  };
  for (const o of operations) {
    if (o.modelTransport || o.mcpTransport || o.protocolCall) continue;
    if (o.pairId !== null && o.side === "server") continue;
    addChild(o.toolSpanRef, o.access);
  }
  for (const r of rows) {
    if (r.obsKind !== "record_write" || !inTurn(r)) continue;
    addChild(
      ancestor(r, (a) => toolIds.has(a.spanId))?.spanId ?? null,
      "write",
    );
  }
  const declaredOf = new Map<string, DeclaredOperation>();
  for (const t of tools) {
    const declared = parseDeclaredOperation(t.toolDeclaredOp ?? undefined);
    const group = groupByTool.get(t.spanId);
    if (
      declared !== undefined &&
      group !== undefined &&
      !declaredOf.has(group)
    ) {
      declaredOf.set(group, declared);
    }
  }
  const ordered = [...tools].sort(
    (x, y) =>
      (microsOf(x.startedAt) ?? Infinity) -
        (microsOf(y.startedAt) ?? Infinity) || x.seq - y.seq,
  );
  const assembled = assembleTurnCalls(
    operations,
    writes,
    ordered.map((t) => ({
      id: t.spanId,
      spanRef: t.spanId,
      startedAt: t.startedAt === null ? null : parseSpanTime(t.startedAt),
    })),
    steps,
    { environmentId: chain.environmentId, traceId, stepSpanRef },
  );
  const calls = ordered.map((t): TurnToolCall => {
    const group = groupByTool.get(t.spanId) ?? `span:${t.spanId}`;
    const declared = declaredOf.get(group) ?? null;
    const access = deriveToolAccess(
      children.get(group) ?? [],
      declared ?? undefined,
    );
    return {
      id: t.spanId,
      spanRef: t.spanId,
      span: spanLinkOf(chain.environmentId, traceId, t.spanId),
      toolName: t.toolName ?? "unknown",
      side: t.toolSide ?? "client",
      kind: t.toolKind,
      tool: isToolRow(t),
      status: t.toolStatus,
      pairId: t.pairId,
      remote: t.toolRemote ?? false,
      startedAt:
        t.startedAt === null ? null : parseSpanTime(t.startedAt).toISOString(),
      endedAt:
        t.endedAt === null ? null : parseSpanTime(t.endedAt).toISOString(),
      serverName: t.toolServer,
      access,
      declaredOperation:
        parseDeclaredOperation(t.toolDeclaredOp ?? undefined) ?? null,
      declaredMismatch: declaredMismatch(declared, access),
      activity: assembled.byTool.get(t.spanId) ?? {
        operations: [],
        writes: [],
        transport: [],
      },
    };
  });
  return {
    calls,
    outsideTool: assembled.outsideTool,
    protocolCalls: assembled.protocolCalls,
    modelTransport: assembled.modelTransport,
  };
}

const durationOf = (row: OperationRow): number | null =>
  row.endedAt === null
    ? null
    : Math.max(0, row.endedAt.getTime() - row.startedAt.getTime());

/** One operation row as the API shows it; `others` are the rows of the same MCP pair. */
function viewOf(
  row: OperationRow,
  others: readonly OperationRow[],
): OperationView {
  const all = [row, ...others];
  const sides = (["client", "server"] as const).filter((s) =>
    all.some((r) => r.side === s),
  );
  const first = <T>(pick: (r: OperationRow) => T | null): T | null => {
    for (const r of all) {
      const value = pick(r);
      if (value !== null) return value;
    }
    return null;
  };
  return {
    id: row.id,
    span: spanLinkOf(row.environmentId, row.traceRef, row.spanRef),
    protocol: row.protocol,
    sides,
    paired: sides.length > 1,
    method: row.operation,
    scheme: row.scheme,
    host: row.host,
    port: row.port,
    // The server span names the server and the resource when the client does not (D19, D20).
    target: first((r) => r.target),
    targetTemplate: first((r) => r.targetTemplate),
    templateDerived: row.templateDerived,
    system: row.system,
    serverName: first((r) => r.serverName),
    statusCode: first((r) => r.statusCode),
    status: all.some((r) => r.status === "error")
      ? "error"
      : first((r) => r.status),
    declaredOperation: row.declaredOperation,
    access: row.access,
    accessBasis: row.accessBasis,
    protocolCall: row.protocolCall,
    startedAt: row.startedAt.toISOString(),
    endedAt: row.endedAt?.toISOString() ?? null,
    durationMs: durationOf(row),
    transport: [],
  };
}

/**
 * One view per operation, the two rows of an MCP pair as one (R3): the client row speaks for the
 * call (its times, its tool call) and the server row adds what only it knows. A row with no
 * `pair_id` is a call seen from one side. Order: start of the speaking row.
 */
export function operationViews<R extends OperationRow>(
  rows: readonly R[],
): { view: OperationView; row: R; spans: string[] }[] {
  // A pair id is unique inside a trace only (a session id and a request id).
  const keyOf = (r: OperationRow): string => `${r.traceRef}|${r.pairId}`;
  const byPair = new Map<string, R[]>();
  for (const r of rows) {
    if (r.pairId === null) continue;
    byPair.set(keyOf(r), [...(byPair.get(keyOf(r)) ?? []), r]);
  }
  const out: { view: OperationView; row: R; spans: string[] }[] = [];
  const done = new Set<string>();
  for (const r of rows) {
    if (r.pairId === null) {
      out.push({ view: viewOf(r, []), row: r, spans: [r.spanRef] });
      continue;
    }
    if (done.has(keyOf(r))) continue;
    done.add(keyOf(r));
    const group = byPair.get(keyOf(r)) ?? [r];
    const speaker = group.find((g) => g.side === "client") ?? r;
    out.push({
      view: viewOf(
        speaker,
        group.filter((g) => g !== speaker),
      ),
      row: speaker,
      spans: group.map((g) => g.spanRef),
    });
  }
  return out.sort(
    (a, b) =>
      a.row.startedAt.getTime() - b.row.startedAt.getTime() ||
      a.row.id - b.row.id,
  );
}

/** Most steps listed under one write: a write with a runaway tree stays readable. */
const MAX_INSIDE_STEPS = 50;

/** Steps of a trace indexed for walking up (ancestors) and down (children) from a write span. */
function stepTree(steps: readonly TraceStepRow[]) {
  const byRef = new Map(steps.map((s) => [s.spanRef, s]));
  const children = new Map<string, TraceStepRow[]>();
  for (const s of steps) {
    if (s.parentSpanRef === null) continue;
    children.set(s.parentSpanRef, [
      ...(children.get(s.parentSpanRef) ?? []),
      s,
    ]);
  }
  return { byRef, children };
}

type StepTree = ReturnType<typeof stepTree>;

/** True when `s` is at or above the tool: it started before the tool did. */
const startsBefore = (
  s: TraceStepRow,
  tool: { startedAt: Date | null } | undefined,
): boolean =>
  tool?.startedAt != null && s.startedAt.getTime() < tool.startedAt.getTime();

/**
 * The nearest steps above a write span, outermost first, up to the step the turn runs in
 * (exclusive); with a tool, only those that started at or after the tool did.
 */
function stepsAround(
  spanRef: string,
  tool: { startedAt: Date | null } | undefined,
  place: TurnPlace,
  tree: StepTree,
): TraceStepRow[] {
  const around: TraceStepRow[] = [];
  const seen = new Set<string>([spanRef]);
  let cursor = tree.byRef.get(spanRef)?.parentSpanRef ?? null;
  while (cursor !== null && cursor !== place.stepSpanRef && !seen.has(cursor)) {
    seen.add(cursor);
    const s = tree.byRef.get(cursor);
    if (s === undefined || startsBefore(s, tool)) break;
    around.unshift(s);
    cursor = s.parentSpanRef;
  }
  return around;
}

/** Every step under a span, depth first in start order, at most `MAX_INSIDE_STEPS`. */
function stepsInside(
  spanRef: string,
  tree: StepTree,
): { step: TraceStepRow; depth: number }[] {
  const out: { step: TraceStepRow; depth: number }[] = [];
  const seen = new Set<string>([spanRef]);
  const walk = (ref: string, depth: number): void => {
    for (const child of tree.children.get(ref) ?? []) {
      if (out.length >= MAX_INSIDE_STEPS || seen.has(child.spanRef)) return;
      seen.add(child.spanRef);
      out.push({ step: child, depth });
      walk(child.spanRef, depth + 1);
    }
  };
  walk(spanRef, 0);
  return out;
}

/** The steps that place one write: `around` it (see `stepsAround`) and `inside` its span. */
function writeSteps(
  w: RecordWriteRow,
  tool: { startedAt: Date | null } | undefined,
  place: TurnPlace,
  tree: StepTree,
  summary: (s: TraceStepRow) => StepSummary,
): WriteStepView[] {
  if (w.spanRef === null) return [];
  return [
    ...stepsAround(w.spanRef, tool, place, tree).map(
      (s, depth): WriteStepView => ({
        ...summary(s),
        relation: "around",
        depth,
      }),
    ),
    ...stepsInside(w.spanRef, tree).map(
      ({ step: s, depth }): WriteStepView => ({
        ...summary(s),
        relation: "inside",
        depth,
      }),
    ),
  ];
}

function writeView(
  w: RecordWriteRow,
  tool: { startedAt: Date | null } | undefined,
  place: TurnPlace,
  tree: ReturnType<typeof stepTree>,
): RecordWriteView {
  const summary = (s: TraceStepRow): StepSummary => ({
    span: spanLinkOf(place.environmentId, place.traceId, s.spanRef),
    name: s.name,
    status: s.status,
    attempt: s.attempt,
    startedAt: s.startedAt.toISOString(),
    durationMs:
      s.endedAt === null
        ? null
        : Math.max(0, s.endedAt.getTime() - s.startedAt.getTime()),
  });
  const own = w.spanRef === null ? undefined : tree.byRef.get(w.spanRef);
  return {
    sourceId: w.sourceId,
    source: w.dataSource ?? "",
    id: w.recordId ?? w.sourceId,
    version: w.version,
    writer: w.writer,
    observedAt: new Date(w.observedAt).toISOString(),
    span:
      w.spanRef === null
        ? null
        : spanLinkOf(place.environmentId, place.traceId, w.spanRef),
    write: own === undefined ? null : summary(own),
    steps: writeSteps(w, tool, place, tree, summary),
  };
}

/** Everything a turn did besides its tool calls' own rows. */
export interface TurnCalls {
  /** Activity by tool span id. */
  byTool: Map<string, CallActivity>;
  outsideTool: CallActivity;
  protocolCalls: ProtocolCalls;
  modelTransport: ModelTransport[];
}

/**
 * Sorts the operations and writes of a turn into their places: the model transport under its
 * model call (R2), the protocol calls of every tool in one group (D12), the rest under the tool
 * call that ran them or "Outside a tool". A write whose tool is not in the turn goes outside:
 * nothing is hidden (S1). `calls` are the tool call rows of the turn (id and span).
 */
export function assembleTurnCalls(
  operations: readonly TurnOperationRow[],
  writes: readonly RecordWriteRow[],
  calls: readonly { id: string; spanRef: string; startedAt: Date | null }[],
  steps: readonly TraceStepRow[],
  place: TurnPlace,
): TurnCalls {
  const tree = stepTree(steps);
  const toolBySpan = new Map(calls.map((c) => [c.spanRef, c]));
  const toolIdBySpan = new Map(calls.map((c) => [c.spanRef, c.id]));
  const toolIds = new Set(calls.map((c) => c.id));
  const byTool = new Map<string, CallActivity>();
  const outsideTool: CallActivity = {
    operations: [],
    writes: [],
    transport: [],
  };
  const activityOf = (toolId: string | null): CallActivity => {
    if (toolId === null || !toolIds.has(toolId)) return outsideTool;
    const found = byTool.get(toolId);
    if (found !== undefined) return found;
    const created: CallActivity = { operations: [], writes: [], transport: [] };
    byTool.set(toolId, created);
    return created;
  };
  const transport = new Map<
    string,
    {
      trace: Pick<OperationRow, "environmentId" | "traceRef">;
      ops: OperationView[];
    }
  >();
  const protocol: OperationView[] = [];
  const viewBySpan = new Map<string, OperationView>();
  const mcpTransport: { view: OperationView; ref: string }[] = [];
  const views = operationViews(operations);
  for (const { view, row, spans } of views) {
    for (const span of spans) viewBySpan.set(span, view);
    if (row.modelTransport) {
      const ref = row.llmCallRef ?? "";
      transport.set(ref, {
        trace: row,
        ops: [...(transport.get(ref)?.ops ?? []), view],
      });
    } else if (row.mcpTransport) {
      mcpTransport.push({ view, ref: row.llmCallRef ?? "" });
    } else if (row.protocolCall) {
      protocol.push(view);
    } else {
      activityOf(row.toolSpanRef).operations.push(view);
    }
  }
  // The transport of an MCP call goes under it: under its operation, else under its tool call.
  for (const { view, ref } of mcpTransport) {
    const host = viewBySpan.get(ref);
    const toolId = toolIdBySpan.get(ref);
    if (host !== undefined) host.transport.push(view);
    else activityOf(toolId ?? null).transport.push(view);
  }
  for (const w of writes) {
    const tool =
      w.toolSpanRef === null ? undefined : toolBySpan.get(w.toolSpanRef);
    activityOf(tool?.id ?? null).writes.push(writeView(w, tool, place, tree));
  }
  return {
    byTool,
    outsideTool,
    protocolCalls: {
      count: protocol.length,
      methods: [
        ...new Set(
          protocol.flatMap((p) => (p.method === null ? [] : [p.method])),
        ),
      ],
      operations: protocol,
    },
    modelTransport: [...transport].map(([llmCallRef, { trace, ops }]) => ({
      llmCallRef,
      llmCall: spanLinkOf(trace.environmentId, trace.traceRef, llmCallRef),
      operations: ops,
    })),
  };
}

/** Which operation spans of one trace `readOperationViews` reads. */
export type OperationScope =
  { spanIds: readonly string[] } | { stepSpanId: string; trace: LabeledTrace };

/**
 * The operation views (HTTP, database, MCP calls) of some spans of one trace: the spans named by
 * `spanIds`, or the spans `labelTrace` puts in the step `stepSpanId` (pass the labelled trace).
 * Same builder as the turn calls (`operationRowOf`, `operationViews`): the two rows of an MCP pair
 * are one view. At most `limit` views, in start order; `truncated` says there were more.
 */
export async function readOperationViews(
  tx: TenantTx,
  chain: LedgerContext,
  traceId: string,
  scope: OperationScope,
  limit: number,
): Promise<{ operations: OperationView[]; truncated: boolean }> {
  const rows = await tx
    .select()
    .from(span)
    .where(
      and(
        ...inChain(span, chain),
        eq(span.traceId, traceId),
        sql`${span.appProtocol} is not null`,
        sql`not exists (select 1 from span n where n.tenant_id = ${span.tenantId} and n.project_id = ${span.projectId} and n.environment_id = ${span.environmentId} and n.trace_id = ${span.traceId} and n.span_id = ${span.spanId} and n.seq > ${span.seq})`,
      ),
    );
  const wanted =
    "spanIds" in scope
      ? new Set(scope.spanIds)
      : new Set(
          rows
            .filter(
              (r) =>
                scope.trace.labels.spans.get(r.spanId)?.step.value ===
                scope.stepSpanId,
            )
            .map((r) => r.spanId),
        );
  const views = operationViews(
    rows.flatMap((r) =>
      wanted.has(r.spanId)
        ? (operationRowOf(chain.environmentId, r) ?? [])
        : [],
    ),
  );
  return {
    operations: views.slice(0, limit).map(({ view }) => view),
    truncated: views.length > limit,
  };
}
