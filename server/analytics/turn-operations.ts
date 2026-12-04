/**
 * The calls of one turn (6-2 T11): the operations (HTTP, database, MCP) under each tool call, the
 * records the tools wrote (`data.write`), the calls outside any tool, the MCP protocol calls and
 * the transport of the model calls. Reads the derived tables only. Pure assembly (`assembleTurnCalls`)
 * apart from the two reads. Never carries content (AC12): the columns hold none.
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
import { callOperation, sourceEvent, step, turn } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { spanLinkOf } from "../trace/refs";
import { inChain } from "./slice";

type OperationRow = typeof callOperation.$inferSelect;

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
  /** `turn.step_span_ref`: steps at or above it are above the turn, not around its writes. */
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

/** The operations of a turn in start order (then arrival order), and the records its trace wrote. */
export async function readTurnCalls(
  tx: TenantTx,
  chain: LedgerContext,
  turnId: number,
): Promise<{
  operations: OperationRow[];
  writes: RecordWriteRow[];
  steps: TraceStepRow[];
}> {
  const operations = tx
    .select()
    .from(callOperation)
    .where(
      and(...inChain(callOperation, chain), eq(callOperation.turnId, turnId)),
    )
    .orderBy(asc(callOperation.startedAt), asc(callOperation.id));
  // `data.write` events of the trace of the turn: the join of the 6-2 spec, `turn.trace_id =
  // source_event.trace_ref`, scoped to the environment on both sides. It relies on an invariant of
  // `dedup`: a trace has at most one turn (`turn_key_uq` is (trace, root span), but the draft step
  // picks one root per trace). With two turns in a trace, every write would show in both; keep the
  // invariant, or store the turn id on the event (as `linkRecordWrites` stores the tool span).
  const writes = tx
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
    .innerJoin(
      turn,
      and(
        ...inChain(turn, chain),
        eq(turn.traceId, sourceEvent.traceRef),
        eq(turn.id, turnId),
      ),
    )
    .where(and(...inChain(sourceEvent, chain), eq(sourceEvent.kind, "record")))
    .orderBy(asc(sourceEvent.observedAt), asc(sourceEvent.id));
  // The steps of the same trace, in one read for every write of the turn (no query per write).
  const steps = tx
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
    .innerJoin(
      turn,
      and(
        ...inChain(turn, chain),
        eq(turn.traceId, step.traceRef),
        eq(turn.id, turnId),
      ),
    )
    .where(and(...inChain(step, chain)))
    .orderBy(asc(step.startedAt), asc(step.id));
  const [ops, written, traceSteps] = await Promise.all([
    operations,
    writes,
    steps,
  ]);
  return { operations: ops, writes: written, steps: traceSteps };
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
export function operationViews(
  rows: readonly OperationRow[],
): { view: OperationView; row: OperationRow; spans: string[] }[] {
  // A pair id is unique inside a trace only (a session id and a request id).
  const keyOf = (r: OperationRow): string => `${r.traceRef}|${r.pairId}`;
  const byPair = new Map<string, OperationRow[]>();
  for (const r of rows) {
    if (r.pairId === null) continue;
    byPair.set(keyOf(r), [...(byPair.get(keyOf(r)) ?? []), r]);
  }
  const out: { view: OperationView; row: OperationRow; spans: string[] }[] = [];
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
  /** Activity by tool call id. */
  byTool: Map<number, CallActivity>;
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
  operations: readonly OperationRow[],
  writes: readonly RecordWriteRow[],
  calls: readonly { id: number; spanRef: string; startedAt: Date | null }[],
  steps: readonly TraceStepRow[],
  place: TurnPlace,
): TurnCalls {
  const tree = stepTree(steps);
  const toolBySpan = new Map(calls.map((c) => [c.spanRef, c]));
  const toolIdBySpan = new Map(calls.map((c) => [c.spanRef, c.id]));
  const toolIds = new Set(calls.map((c) => c.id));
  const byTool = new Map<number, CallActivity>();
  const outsideTool: CallActivity = {
    operations: [],
    writes: [],
    transport: [],
  };
  const activityOf = (toolId: number | null): CallActivity => {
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
      activityOf(row.toolCallId).operations.push(view);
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
