/**
 * Turns read from `span`: the latest versions of the spans of a trace, labelled by `labelTrace`,
 * and the turns, tool calls and conversation order that come out of them. A turn is the unit
 * `labelTrace` returns; it has no row. Every read here starts from a narrowed set of trace ids
 * (a page, one conversation), never from a window.
 */
import { and, asc, desc, eq, inArray, sql } from "drizzle-orm";
import {
  UNNAMED_TOOL,
  type AgentRef,
  type OmissionCounts,
  type TurnSummary,
} from "#shared/agent-read";
import { span } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { RETRIEVAL_SPAN } from "../semconv/generated";
import {
  labelTrace,
  type LabelSpan,
  type TraceLabels,
  type TraceTurn,
} from "../trace/label";
import type { TenantTx } from "../utils/tenant";
import {
  conversationRefOf,
  parseTurnRef,
  turnRefOf,
  type TurnKey,
} from "./refs";
import { agentRefOf, inChain } from "./slice";
import { MAX_TRACES_PER_LOAD } from "./trace-labels";

/** The columns of `span` the turn readers use: those of `labelTrace` and what a turn page shows. */
const detailColumns = {
  id: span.id,
  seq: span.seq,
  receivedAt: span.receivedAt,
  traceId: span.traceId,
  spanId: span.spanId,
  parentSpanId: span.parentSpanId,
  name: span.name,
  serviceName: span.serviceName,
  startedAt: span.startedAt,
  endedAt: span.endedAt,
  status: span.status,
  conversationKey: span.conversationKey,
  conversationTitle: span.conversationTitle,
  endUserRef: span.endUserRef,
  pipelineRef: span.pipelineRef,
  pipelineName: span.pipelineName,
  stepName: span.stepName,
  stepKind: span.stepKind,
  stepAttempt: span.stepAttempt,
  stepStatus: span.stepStatus,
  turnKind: span.turnKind,
  agentName: span.agentName,
  agentKey: span.agentKey,
  llmOperation: span.llmOperation,
  llmModel: span.llmModel,
  llmTokensIn: span.llmTokensIn,
  llmTokensOut: span.llmTokensOut,
  toolName: span.toolName,
  toolKind: span.toolKind,
  toolSide: span.toolSide,
  toolRemote: span.toolRemote,
  toolStatus: span.toolStatus,
  toolServer: span.toolServer,
  toolDeclaredOp: span.toolDeclaredOp,
  pairId: span.pairId,
};

/** A latest span version with the columns `detailColumns` selects. */
export type DetailSpan = LabelSpan & {
  id: number;
  seq: number;
  receivedAt: Date;
  name: string;
  serviceName: string | null;
  conversationTitle: string | null;
  toolName: string | null;
  pipelineName: string | null;
  stepAttempt: number | null;
  stepStatus: string | null;
  toolSide: string | null;
  toolRemote: boolean | null;
  toolStatus: string | null;
  toolServer: string | null;
  toolDeclaredOp: string | null;
  pairId: string | null;
};

/** A trace of latest span versions with the labels the per-trace rules give them. */
export interface DetailTrace {
  traceId: string;
  spans: DetailSpan[];
  byId: Map<string, DetailSpan>;
  labels: TraceLabels;
}

/**
 * The latest version of every span of these traces, labelled. Run it on a page that is already
 * narrowed (traces by id, in batches of {@link MAX_TRACES_PER_LOAD}): it reads all the spans of each
 * trace through `span_identity_idx`. A trace with no span is absent from the map.
 */
export async function loadDetailTraces(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Map<string, DetailTrace>> {
  const out = new Map<string, DetailTrace>();
  const unique = [...new Set(traceIds)];
  for (let i = 0; i < unique.length; i += MAX_TRACES_PER_LOAD) {
    const batch = unique.slice(i, i + MAX_TRACES_PER_LOAD);
    const rows = await tx
      .selectDistinctOn([span.traceId, span.spanId], detailColumns)
      .from(span)
      .where(and(...inChain(span, chain), inArray(span.traceId, batch)))
      .orderBy(asc(span.traceId), asc(span.spanId), desc(span.seq));
    const grouped = new Map<string, DetailSpan[]>();
    for (const row of rows) {
      const list = grouped.get(row.traceId);
      if (list) list.push(row);
      else grouped.set(row.traceId, [row]);
    }
    for (const [traceId, spans] of grouped) {
      const byId = new Map(spans.map((s) => [s.spanId, s]));
      out.set(traceId, {
        traceId,
        spans,
        byId,
        labels: labelTrace(spans),
      });
    }
  }
  return out;
}

/** A turn of a trace with its ref and the conversation and agent it belongs to. */
export interface TurnView {
  ref: string;
  key: TurnKey;
  trace: DetailTrace;
  turn: TraceTurn;
  /** The conversation key (`labelTrace` label); null when the turn names none. */
  conversationKey: string | null;
  /** The agent id of the turn span; null when it names none. */
  agentId: string | null;
}

/** The turns of a trace, in turn order (start time). */
export function turnViewsOf(trace: DetailTrace): TurnView[] {
  return trace.labels.turns.map((turn) => {
    const key = { traceId: trace.traceId, spanId: turn.turnSpanId };
    return {
      ref: turnRefOf(key),
      key,
      trace,
      turn,
      conversationKey: turn.conversation.value,
      agentId: turn.agent,
    };
  });
}

/** The ref of the conversation of a turn; null when it names none. */
export const conversationRefOfTurn = (t: Pick<TurnView, "conversationKey">) =>
  t.conversationKey === null ? null : conversationRefOf(t.conversationKey);

/** Turn time as the lists order it: its start, else its end; null sorts first. */
export function turnTimeOf(t: Pick<TurnView, "turn">): string | null {
  return t.turn.startedAt ?? t.turn.endedAt;
}

/** The order of the turns of a conversation: time (a turn with none first), then ref. */
export function compareTurns(a: TurnView, b: TurnView): number {
  const x = turnTimeOf(a);
  const y = turnTimeOf(b);
  if (x !== y) {
    if (x === null) return -1;
    if (y === null) return 1;
    const dt = Date.parse(x) - Date.parse(y);
    if (dt !== 0 && !Number.isNaN(dt)) return dt;
    if (x !== y && Number.isNaN(dt)) return x < y ? -1 : 1;
  }
  return a.ref < b.ref ? -1 : a.ref > b.ref ? 1 : 0;
}

export const iso = (t: string | null): string | null =>
  t === null ? null : new Date(t).toISOString();

/** Wire form of a turn. `seq` is its 1-based place in its conversation. */
export function toTurnSummary(
  t: TurnView,
  seq: number | null,
  omissionsByKind: OmissionCounts,
): TurnSummary {
  return {
    id: t.ref,
    ref: t.ref,
    conversationRef: conversationRefOfTurn(t),
    seq,
    traceId: t.key.traceId,
    startedAt: iso(t.turn.startedAt),
    endedAt: iso(t.turn.endedAt),
    tokensIn: t.turn.tokensIn,
    tokensOut: t.turn.tokensOut,
    model: t.turn.model,
    status: t.turn.status,
    omissionsByKind,
  };
}

/**
 * The trace ids of a conversation, ordered by the first start of the spans that carry its key.
 * Index-only read of `span_conversation_idx`.
 */
export async function conversationTraceIds(
  tx: TenantTx,
  chain: LedgerContext,
  conversationKey: string,
): Promise<string[]> {
  const rows = await tx
    .select({
      traceId: span.traceId,
      first: sql<string | null>`min(${span.startedAt})`,
    })
    .from(span)
    .where(
      and(...inChain(span, chain), eq(span.conversationKey, conversationKey)),
    )
    .groupBy(span.traceId)
    .orderBy(sql`2 asc nulls first`, asc(span.traceId));
  return rows.map((r) => r.traceId);
}

/**
 * Every turn of a conversation in order, with its 1-based `seq`. It labels all the traces of the
 * conversation, so it grows with the size of one conversation, not of the environment.
 */
export async function conversationTurns(
  tx: TenantTx,
  chain: LedgerContext,
  conversationKey: string,
): Promise<{ turns: TurnView[]; traces: Map<string, DetailTrace> }> {
  const traces = await loadDetailTraces(
    tx,
    chain,
    await conversationTraceIds(tx, chain, conversationKey),
  );
  const turns = [...traces.values()]
    .flatMap(turnViewsOf)
    .filter((t) => t.conversationKey === conversationKey)
    .sort(compareTurns);
  return { turns, traces };
}

/** The turn of a ref and its trace, labelled; null when the ref is no turn of the environment. */
export async function loadTurn(
  tx: TenantTx,
  chain: LedgerContext,
  ref: string,
): Promise<TurnView | null> {
  const key = parseTurnRef(ref);
  if (key === null) return null;
  const trace = (await loadDetailTraces(tx, chain, [key.traceId])).get(
    key.traceId,
  );
  if (trace === undefined) return null;
  return turnViewsOf(trace).find((t) => t.key.spanId === key.spanId) ?? null;
}

/** An agent as the read API names it, from the spans of the turns: its name, else its service. */
export function agentRefOfTurn(t: TurnView): AgentRef | null {
  if (t.agentId === null) return null;
  const s = t.trace.byId.get(t.turn.turnSpanId);
  return agentRefOf(t.agentId, s?.serviceName ?? null, s?.agentName ?? null);
}

// ---------------------------------------------------------------------------------------------
// Tool calls of a turn
// ---------------------------------------------------------------------------------------------

/** A span that is a tool call row: it names a tool or a tool kind. */
export const isToolSpan = (s: DetailSpan): boolean =>
  s.toolName !== null || s.toolKind !== null;

/** The kind of a call, `tool` when the span says none. */
export const callKindOf = (s: DetailSpan): string => s.toolKind ?? "tool";

/** The name of a call, `unknown` when the span names none. */
export const callNameOf = (s: DetailSpan): string => s.toolName ?? UNNAMED_TOOL;

/** The one definition of a tool call, as `isToolCall` in SQL: kind `tool`, or a named retrieval. */
export function isToolCallSpan(s: DetailSpan): boolean {
  const kind = callKindOf(s);
  return (
    kind === "tool" ||
    (kind === "retrieval" && callNameOf(s) !== RETRIEVAL_SPAN)
  );
}

/**
 * The logical key of each call of a turn (span id -> key): a client and server pair counts once.
 * Rows with the same pair id are one call; a server row with no pair id joins the client row of the
 * same name that started last before it (the same rule as `turn-sql.ts`); any other row is its own.
 */
export function logicalKeys(calls: readonly DetailSpan[]): Map<string, string> {
  const out = new Map<string, string>();
  const ordered = [...calls].sort(
    (a, b) =>
      callNameOf(a).localeCompare(callNameOf(b)) ||
      compareCalls(a, b) ||
      Number(b.toolSide === "client") - Number(a.toolSide === "client"),
  );
  let name: string | null = null;
  let client: string | null = null;
  for (const c of ordered) {
    if (callNameOf(c) !== name) {
      name = callNameOf(c);
      client = null;
    }
    const side = c.toolSide ?? "client";
    if (side === "client") client = c.spanId;
    out.set(
      c.spanId,
      c.pairId !== null
        ? `pair:${c.pairId}`
        : `call:${side === "server" && client !== null ? client : c.spanId}`,
    );
  }
  return out;
}

/** Order of the calls of a turn: start (nulls last), arrival, then span id. */
export function compareCalls(a: DetailSpan, b: DetailSpan): number {
  const x = a.startedAt === null ? Infinity : Date.parse(a.startedAt);
  const y = b.startedAt === null ? Infinity : Date.parse(b.startedAt);
  if (x !== y) return x < y ? -1 : 1;
  if (a.seq !== b.seq) return a.seq - b.seq;
  return a.spanId < b.spanId ? -1 : a.spanId > b.spanId ? 1 : 0;
}

/** The tool call spans of a turn, in order: the tool spans `labelTrace` assigns to the turn. */
export function callsOfTurn(
  trace: DetailTrace,
  turnSpanId: string,
): DetailSpan[] {
  return trace.spans
    .filter(
      (s) =>
        isToolSpan(s) &&
        trace.labels.spans.get(s.spanId)?.turn.value === turnSpanId,
    )
    .sort(compareCalls);
}

/** Whether the call span failed (the span status, as the tool call row had it). */
export const callFailed = (s: DetailSpan): boolean =>
  (s.toolStatus ?? s.status) === "error";

/** The status text of a call: the tool's own, else the span's. */
export const callStatusOf = (s: DetailSpan): string => s.toolStatus ?? s.status;

// ---------------------------------------------------------------------------------------------
// Retrieved items of the calls of a turn
// ---------------------------------------------------------------------------------------------

/** A retrieved item as `span_document` holds it. */
export interface ItemRow {
  /** Span id of the call that returned it. */
  callSpanId: string;
  rank: number;
  itemRef: string;
  score: number | null;
  kind: string;
  contentHash: string | null;
  textHash: string | null;
  declared: Record<string, string> | null;
  verifiable: boolean;
  identified: boolean;
}

/**
 * The first `perCall` items of each call by rank (the rest is cut in SQL, not read), by call span
 * id. One query over `span_document` by span row id.
 */
export async function loadItems(
  tx: TenantTx,
  calls: readonly DetailSpan[],
  perCall: number,
): Promise<Map<string, ItemRow[]>> {
  const out = new Map<string, ItemRow[]>();
  if (calls.length === 0) return out;
  const byRow = new Map(calls.map((c) => [c.id, c.spanId]));
  const rows = await tx.execute<{
    span_id: number;
    rank: number;
    item_ref: string;
    score: number | null;
    kind: string;
    content_hash: string | null;
    text_hash: string | null;
    declared: Record<string, string> | null;
    verifiable: boolean;
    identified: boolean;
  }>(sql`
    select * from (
      select d.span_id, d.rank, d.item_ref, d.score, d.kind, d.content_hash, d.text_hash,
             d.declared, d.verifiable, d.identified,
             row_number() over (partition by d.span_id order by d.rank) as pos
      from span_document d where d.span_id in (${sql.join(
        [...byRow.keys()].map((i) => sql`${i}`),
        sql`, `,
      )})) x
    where x.pos <= ${perCall} order by x.span_id, x.rank`);
  for (const r of rows) {
    const callSpanId = byRow.get(Number(r.span_id));
    if (callSpanId === undefined) continue;
    const list = out.get(callSpanId) ?? [];
    list.push({
      callSpanId,
      rank: r.rank,
      itemRef: r.item_ref,
      score: r.score,
      kind: r.kind,
      contentHash: r.content_hash,
      textHash: r.text_hash,
      declared: r.declared,
      verifiable: r.verifiable,
      identified: r.identified,
    });
    out.set(callSpanId, list);
  }
  return out;
}

/**
 * Microseconds since the epoch of a timestamp text (`2026-12-08 10:00:00.123456+00` or ISO 8601);
 * null when absent or unparsable.
 */
export function parseMicros(text: string | null): number | null {
  if (text === null) return null;
  const m =
    /^(\d{4}-\d\d-\d\d)[ T](\d\d:\d\d:\d\d)(?:\.(\d+))?(Z|[+-]\d\d(?::?\d\d)?)?$/.exec(
      text,
    );
  if (!m) return null;
  const zone =
    m[4] === undefined || m[4] === "Z"
      ? "Z"
      : m[4].length === 3
        ? `${m[4]}:00`
        : m[4].length === 5
          ? `${m[4].slice(0, 3)}:${m[4].slice(3)}`
          : m[4];
  const ms = Date.parse(`${m[1]}T${m[2]}${zone}`);
  if (Number.isNaN(ms)) return null;
  return ms * 1000 + Number((m[3] ?? "").padEnd(6, "0").slice(0, 6));
}
