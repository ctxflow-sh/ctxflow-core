/**
 * Omissions: what a turn shows it lacks. There is no view: a turn's omissions are computed from the
 * spans of its trace (`labelTrace` gives the turn and its calls), a window's counts from the SQL turn
 * set of `turn-sql.repo.ts`. A kind whose signals are missing in the environment is `unavailable` with the
 * reason, never 0, and its rows are hidden. Kinds:
 * - `no_retrieval`: an agent turn with no retrieval call and no remote client call without a server
 *   twin, of an agent that retrieves at all; low confidence (listed, not counted) when it used tools;
 * - `tool_failed`: a logical tool call (a client and server pair is one) with status error;
 * - `retrieval_failed`: the same for a call that is no tool call (generic retrieval, rerank);
 * - `stale_context`: a retrieved item whose source was deleted or changed (C6 stale).
 * Pure function of the database: the caller opens the tenant transaction.
 */
import { validation } from "../errors";
import { sql, type SQL } from "drizzle-orm";
import { createHash } from "node:crypto";
import { MAX_ITEMS_PER_CALL, type OmissionCounts } from "#shared/agent-read";
import {
  OMISSION_CATALOG,
  OMISSION_KINDS,
  type Omission,
  type OmissionKind,
  type OmissionKindSummary,
  type OmissionPage,
  type OmissionsQuery,
  type OmissionSummary,
  type UnavailableOmissionKind,
} from "#shared/omissions";
import type { SignalId } from "#shared/capabilities";
import { staleContextUnavailable, LINEAGE_REASON_TEXT } from "#shared/lineage";
import type { MetricsQuery, Unavailable } from "#shared/metrics";
import { z } from "zod";
import type { LedgerContext } from "../ledger";
import { decodeJsonCursor, validCursorTime } from "../utils/page";
import { dbOf, type Tx } from "../utils/tenant";
import { MemoKey } from "../utils/tx-memo";
import {
  staleContextAggregate,
  STALE_CONTEXT_CAPPED_REASON,
  staleContextAvailability,
  evaluateItems,
  withoutJit,
  type StaleContextScope,
  type LineageItem,
} from "./lineage.repo";
import {
  anyRetrievalCall,
  presentSignals,
  unavailableWhy,
} from "./metrics.repo";
import { agentTurnSpan, compareText } from "./slice.repo";
import { activityPredicate } from "../trace/trace.repo";
import {
  agentFilter,
  NO_RETRIEVAL_CANDIDATE,
  NO_RETRIEVAL_ROW,
  windowTurnCtes,
  withoutNestedLoops,
} from "./turn-sql.repo";
import {
  callFailed,
  callKindOf,
  callNameOf,
  callsOfTurn,
  isToolCallSpan,
  loadDetailTraces,
  loadItems,
  logicalKeys,
  parseMicros,
  turnViewsOf,
  type DetailSpan,
  type TurnView,
} from "./turns.repo";

/** The reason of each kind, null when it is available. */
type KindReasons = Map<OmissionKind, Unavailable | null>;

/**
 * Why each kind is unavailable, null when it is available. `c6` says whether C6 has a known item
 * in the scope of the call: `undefined` when the scope was not checked (the kind is then judged
 * by its signals alone), a reason when no item is known, null when some is.
 */
async function kindReasons(
  tx: Tx,
  chain: LedgerContext,
  known?: ReadonlySet<SignalId>,
  c6?: Unavailable | null,
  retrieval?: boolean,
): Promise<KindReasons> {
  const [present, hasRetrieval] = await Promise.all([
    known ?? presentSignals(tx, chain),
    retrieval ?? anyRetrievalCall(tx, chain),
  ]);
  return new Map(
    OMISSION_KINDS.map((kind) => {
      const spec = OMISSION_CATALOG[kind];
      const base = unavailableWhy(spec, present, hasRetrieval);
      return [
        kind,
        base ?? (spec.needsKnownSourceState === true ? (c6 ?? null) : null),
      ];
    }),
  );
}

/** Whether C6 can be shown for `stale_context` in the scope: undefined when not wanted or lacking signals. */
async function scopeStaleContext(
  tx: Tx,
  chain: LedgerContext,
  scope: StaleContextScope,
  present: ReadonlySet<SignalId>,
  wanted = true,
): Promise<Unavailable | null | undefined> {
  const spec = OMISSION_CATALOG.stale_context;
  if (!wanted || spec.requires.some((s) => !present.has(s))) return undefined;
  return staleContextAvailability(tx, chain, scope);
}

/** The kinds left out, each with its reason. */
function unavailableKinds(reasons: KindReasons): UnavailableOmissionKind[] {
  return OMISSION_KINDS.flatMap((kind) => {
    const why = reasons.get(kind) ?? null;
    return why === null ? [] : [{ kind, ...why }];
  });
}

/** The kinds with no reason against them. */
function availableKinds(reasons: KindReasons): OmissionKind[] {
  return OMISSION_KINDS.filter((k) => reasons.get(k) === null);
}

/** Rows that count: low-confidence omissions are listed (list, turn detail) but never counted. */
const countedOmission = (o: Pick<Omission, "confidence">): boolean =>
  o.confidence === "high";

// ---------------------------------------------------------------------------------------------
// The omissions of a turn
// ---------------------------------------------------------------------------------------------

const agentRetrievesMemo = new MemoKey<boolean>();

/**
 * Whether the agent has a retrieval call in any of its turns (a probe that stops at the first). The
 * retrieval check is a scalar subquery with `limit 1`, which the planner runs once per turn span of the
 * agent and stops at the first hit: as an `exists` it joined the turns to the hash of every retrieval
 * span of the environment first.
 */
async function agentRetrieves(
  tx: Tx,
  chain: LedgerContext,
  agent: string,
): Promise<boolean> {
  return agentRetrievesMemo.run(
    tx,
    `${chain.environmentId}\0${agent}`,
    async () => {
      const rows = await dbOf(tx).execute(sql`
      select 1 from span t
      where t.tenant_id = ${chain.tenantId} and t.project_id = ${chain.projectId}
        and t.environment_id = ${chain.environmentId} and ${agentTurnSpan("t", agent)}
        and (select 1 from span r where r.tenant_id = t.tenant_id and r.project_id = t.project_id
                      and r.environment_id = t.environment_id and r.trace_id = t.trace_id
                      and r.tool_kind = 'retrieval' limit 1) is not null
      limit 1`);
      return rows.length > 0;
    },
  );
}

/** A retrieved item judged stale in a turn. */
interface StaleItem {
  itemRef: string;
  callSpanId: string;
  reasonCode: keyof typeof LINEAGE_REASON_TEXT;
  seqs: number[];
}

/** The items of the calls by call span id, and one of them. */
type CallItems = Awaited<ReturnType<typeof loadItems>>;
type CallItem = NonNullable<ReturnType<CallItems["get"]>>[number];

/** How well an item declares its source: the id counts double the hash. */
const sourceScore = (r: CallItem): number =>
  (r.declared?.["ctxflow.source_id"] ? 2 : 0) +
  (r.declared?.["ctxflow.source_hash"] ? 1 : 0);

/** For each item of a turn, the call that declares it best (the first one on a tie). */
function bestCallPerItem(
  calls: readonly DetailSpan[],
  items: CallItems,
): Map<string, { call: DetailSpan; row: CallItem }> {
  const best = new Map<string, { call: DetailSpan; row: CallItem }>();
  for (const call of calls) {
    for (const row of items.get(call.spanId) ?? []) {
      const have = best.get(row.itemRef);
      if (have === undefined || sourceScore(row) > sourceScore(have.row))
        best.set(row.itemRef, { call, row });
    }
  }
  return best;
}

/** Where the judgement time of an item comes from: its call, or the turn when the call has no start. */
function originOf(
  callT: number | null,
  t: number | null,
): LineageItem["tOrigin"] {
  if (callT !== null) return "tool_call";
  return t === null ? null : "turn";
}

/**
 * The stale items of the turns: one per chunk of a turn (the one that declares the most), judged at
 * the start of its call. A synthesized turn with no client call has none. Items of all the turns are
 * judged together, so the events are read once.
 */
async function staleItemsOf(
  tx: Tx,
  chain: LedgerContext,
  views: readonly TurnView[],
): Promise<Map<string, StaleItem[]>> {
  const out = new Map<string, StaleItem[]>();
  const perTurn = views.map((v) => ({
    v,
    calls: callsOfTurn(v.trace, v.key.spanId),
  }));
  const wanted = perTurn.filter(
    ({ v, calls }) =>
      !v.turn.traceTurn ||
      calls.some((c) => (c.toolSide ?? "client") === "client"),
  );
  const all = wanted.flatMap((w) => w.calls);
  const items = await loadItems(tx, all, MAX_ITEMS_PER_CALL);
  const subjects: LineageItem[] = [];
  const owner: { ref: string; callSpanId: string }[] = [];
  for (const { v, calls } of wanted) {
    for (const { call, row } of bestCallPerItem(calls, items).values()) {
      const callT = parseMicros(call.startedAt);
      const t = callT ?? parseMicros(v.turn.startedAt);
      subjects.push({
        kind: row.kind,
        itemRef: row.itemRef,
        verifiable: row.verifiable,
        declared: row.declared,
        t,
        tOrigin: originOf(callT, t),
      });
      owner.push({ ref: v.ref, callSpanId: call.spanId });
    }
  }
  const evaluated = await evaluateItems(tx, chain, subjects);
  evaluated.forEach((ev, n) => {
    if (ev.verdict.sourceState !== "stale") return;
    const o = owner[n]!;
    const list = out.get(o.ref) ?? [];
    list.push({
      itemRef: subjects[n]!.itemRef,
      callSpanId: o.callSpanId,
      reasonCode: ev.verdict.sourceReasonCode,
      seqs: [...ev.verdict.indexEvidenceSeqs, ...ev.verdict.sourceEvidenceSeqs],
    });
    out.set(o.ref, list);
  });
  return out;
}

const sortedUnique = (xs: number[]): number[] =>
  [...new Set(xs)].sort((a, b) => a - b);

/** What the omissions of one turn share: their common fields, the calls and the evidence seqs. */
interface TurnOmissionCtx {
  base: Pick<
    Omission,
    "turnRef" | "conversationRef" | "agentId" | "occurredAt"
  >;
  calls: readonly DetailSpan[];
  seqOf: (cs: readonly DetailSpan[]) => number[];
}

const isClientCall = (c: DetailSpan): boolean =>
  (c.toolSide ?? "client") === "client";

/** True when a remote client call has no server call that pairs with it. */
function hasUnlinkedCall(calls: readonly DetailSpan[]): boolean {
  const pairKeys = logicalKeys(calls);
  return calls.some(
    (c) =>
      isClientCall(c) &&
      c.toolRemote === true &&
      !calls.some(
        (s) =>
          s.toolSide === "server" &&
          s !== c &&
          pairKeys.get(s.spanId) === pairKeys.get(c.spanId),
      ),
  );
}

/** The `no_retrieval` omission of a turn: none when it has a retrieval, or the agent or turn cannot retrieve. */
function noRetrievalOmissions(
  v: TurnView,
  retrieves: boolean,
  ctx: TurnOmissionCtx,
): Omission[] {
  const { base, calls, seqOf } = ctx;
  const hasRetrieval = calls.some((c) => callKindOf(c) === "retrieval");
  const hasClient = calls.some(isClientCall);
  if (hasRetrieval || hasUnlinkedCall(calls)) return [];
  if (v.turn.traceTurn && !hasClient) return [];
  if (v.agentId !== null && !retrieves) return [];
  const action = calls.some(isToolCallSpan);
  return [
    {
      ...base,
      kind: "no_retrieval",
      subject: "",
      reasonCode: action ? "no_retrieval_tools_only" : "no_retrieval_call",
      reason: action
        ? "The turn used tools but no retrieval"
        : "The turn has no retrieval call",
      confidence: action ? "low" : "high",
      evidence: {
        toolCallIds: calls.map((c) => c.spanId),
        contextItemRefs: [],
        evidenceIds: seqOf(calls),
      },
    },
  ];
}

/** The calls of a turn by logical key (a client call and its server pair share one). */
function groupCalls(calls: readonly DetailSpan[]): Map<string, DetailSpan[]> {
  const keys = logicalKeys(calls);
  const groups = new Map<string, DetailSpan[]>();
  for (const c of calls) {
    const key = keys.get(c.spanId) ?? c.spanId;
    groups.set(key, [...(groups.get(key) ?? []), c]);
  }
  return groups;
}

/** The `tool_failed` and `retrieval_failed` omissions of a turn: one per logical call with a failed side. */
function failedOmissions(ctx: TurnOmissionCtx): Omission[] {
  const { base, calls, seqOf } = ctx;
  const out: Omission[] = [];
  for (const [subject, rows] of groupCalls(calls)) {
    const failing = rows.filter(callFailed);
    if (failing.length === 0) continue;
    const tool = rows.some(isToolCallSpan);
    const sides = [...new Set(failing.map((c) => c.toolSide ?? "client"))]
      .sort()
      .join(" and ");
    const name = [...rows].sort(
      (a, b) =>
        Number(isToolCallSpan(b)) - Number(isToolCallSpan(a)) ||
        Number(b.toolSide === "server") - Number(a.toolSide === "server"),
    )[0]!;
    out.push({
      ...base,
      kind: tool ? "tool_failed" : "retrieval_failed",
      subject,
      reasonCode: tool ? "tool_error" : "retrieval_error",
      reason: `${tool ? "Tool call" : "Retrieval"} ${callNameOf(name)} ended with status error (${sides} side)`,
      confidence: "high",
      evidence: {
        toolCallIds: rows.map((c) => c.spanId),
        contextItemRefs: [],
        evidenceIds: seqOf(rows),
      },
    });
  }
  return out;
}

/** The omissions of one turn, from its labelled trace (all kinds, low confidence included). */
function omissionsOfTurn(
  v: TurnView,
  retrieves: boolean,
  stale: readonly StaleItem[],
): Omission[] {
  const calls = callsOfTurn(v.trace, v.key.spanId);
  const turnSpan = v.trace.byId.get(v.key.spanId);
  const seqOf = (cs: readonly DetailSpan[]): number[] =>
    sortedUnique([
      ...(turnSpan ? [turnSpan.seq] : []),
      ...cs.map((c) => c.seq),
    ]);
  const ctx: TurnOmissionCtx = {
    base: {
      turnRef: v.ref,
      conversationRef: v.conversationRef,
      agentId: v.agentId,
      occurredAt: new Date(
        v.turn.startedAt ?? v.turn.endedAt ?? turnSpan?.receivedAt ?? 0,
      ).toISOString(),
    },
    calls,
    seqOf,
  };
  const staleOmissions: Omission[] = stale.map((s) => {
    const call = v.trace.byId.get(s.callSpanId);
    return {
      ...ctx.base,
      kind: "stale_context",
      subject: s.itemRef,
      reasonCode: s.reasonCode,
      reason: LINEAGE_REASON_TEXT[s.reasonCode],
      confidence: "high",
      evidence: {
        toolCallIds: [s.callSpanId],
        contextItemRefs: [s.itemRef],
        evidenceIds: sortedUnique([...seqOf(call ? [call] : []), ...s.seqs]),
      },
    };
  });
  return [
    ...noRetrievalOmissions(v, retrieves, ctx),
    ...failedOmissions(ctx),
    ...staleOmissions,
  ];
}

/**
 * The omissions of these turns by turn ref, only of `kinds`. Every turn is read from its labelled
 * trace; the stale items of all of them are judged in one pass.
 */
export async function omissionsOfTurns(
  tx: Tx,
  chain: LedgerContext,
  views: readonly TurnView[],
  kinds: readonly OmissionKind[],
): Promise<Map<string, Omission[]>> {
  const out = new Map<string, Omission[]>();
  if (views.length === 0 || kinds.length === 0) return out;
  await withoutJit(tx);
  const agents = [
    ...new Set(views.flatMap((v) => (v.agentId === null ? [] : [v.agentId]))),
  ];
  const retrieving = new Map(
    await Promise.all(
      agents.map(async (a) => [a, await agentRetrieves(tx, chain, a)] as const),
    ),
  );
  const stale = kinds.includes("stale_context")
    ? await staleItemsOf(tx, chain, views)
    : new Map<string, StaleItem[]>();
  for (const v of views) {
    out.set(
      v.ref,
      omissionsOfTurn(
        v,
        v.agentId === null || retrieving.get(v.agentId) === true,
        stale.get(v.ref) ?? [],
      ).filter((o) => kinds.includes(o.kind)),
    );
  }
  return out;
}

/** Omissions per kind, high confidence only. */
export function countsByKind(
  omissions: readonly Omission[],
): Map<OmissionKind, number> {
  const counts = new Map<OmissionKind, number>();
  for (const o of omissions) {
    if (countedOmission(o)) counts.set(o.kind, (counts.get(o.kind) ?? 0) + 1);
  }
  return counts;
}

/**
 * `kind` counts of one subject as the read API returns them: null for a kind that is not
 * available (its signals are missing), never 0.
 */
export function omissionCountsOf(
  available: ReadonlySet<OmissionKind>,
  counts: ReadonlyMap<OmissionKind, number> | undefined,
): OmissionCounts {
  const of = (kind: OmissionKind): number | null =>
    available.has(kind) ? (counts?.get(kind) ?? 0) : null;
  return {
    no_retrieval: of("no_retrieval"),
    tool_failed: of("tool_failed"),
    retrieval_failed: of("retrieval_failed"),
    stale_context: of("stale_context"),
  };
}

/** Omissions of one turn (available kinds only) and the kinds left out with their reason. */
export async function turnOmissions(
  tx: Tx,
  chain: LedgerContext,
  view: TurnView,
): Promise<{ omissions: Omission[]; unavailable: UnavailableOmissionKind[] }> {
  const { available, unavailable } = await conversationOmissionKinds(tx, chain);
  const found = await omissionsOfTurns(tx, chain, [view], available);
  return { omissions: found.get(view.ref) ?? [], unavailable };
}

const kindsMemo = new MemoKey<{
  available: OmissionKind[];
  unavailable: UnavailableOmissionKind[];
}>();

/**
 * The omission kinds the environment can compute (signals present; stale needs a known C6) and
 * those it cannot, with their reason. A kind that is not available is "n/a", never a count of 0.
 */
export function conversationOmissionKinds(
  tx: Tx,
  chain: LedgerContext,
): Promise<{
  available: OmissionKind[];
  unavailable: UnavailableOmissionKind[];
}> {
  return kindsMemo.run(tx, chain.environmentId, async () => {
    const [present, hasRetrieval] = await Promise.all([
      presentSignals(tx, chain),
      anyRetrievalCall(tx, chain),
    ]);
    // `stale_context` needs a known C6 item somewhere in the environment, not only its signals.
    const c6 = await scopeStaleContext(tx, chain, {}, present);
    const reasons = await kindReasons(tx, chain, present, c6, hasRetrieval);
    return {
      available: availableKinds(reasons),
      unavailable: unavailableKinds(reasons),
    };
  });
}

// ---------------------------------------------------------------------------------------------
// The omissions of a slice
// ---------------------------------------------------------------------------------------------

const countRow = z.object({ kind: z.string(), n: z.coerce.number() });

/**
 * Omissions per kind (high confidence) over the turns of the slice, in SQL. `stale_context` is not
 * here: it needs the lineage of every item (`staleContextAggregate`).
 */
async function sliceCounts(
  tx: Tx,
  chain: LedgerContext,
  query: MetricsQuery,
  kinds: readonly OmissionKind[],
): Promise<Map<OmissionKind, number>> {
  const out = new Map<OmissionKind, number>();
  const wanted = kinds.filter((k) => k !== "stale_context");
  if (wanted.length === 0) return out;
  const rows = await withoutNestedLoops(tx, () =>
    dbOf(tx).execute(sql`
    with ${windowTurnCtes(chain, query)},
    failed as (
      select bool_or(c.is_tool) as tool from calls c where true${agentFilter("c", query)}
      group by c.trace_id, c.turn_span, c.lkey having bool_or(c.status = 'error'))
    select 'no_retrieval' as kind, count(*) as n from tstat t
      where ${NO_RETRIEVAL_ROW} and not t.has_action${agentFilter("t", query)}
    union all select 'tool_failed', count(*) from failed where tool
    union all select 'retrieval_failed', count(*) from failed where not tool`),
  );
  for (const r of rows.map((x) => countRow.parse(x))) {
    const kind = wanted.find((k) => k === r.kind);
    if (kind !== undefined) out.set(kind, r.n);
  }
  return out;
}

/**
 * Count per kind in the slice; every kind is listed, an unavailable one with its reason and no
 * count.
 */
export async function omissionSummary(
  tx: Tx,
  chain: LedgerContext,
  query: MetricsQuery,
): Promise<OmissionSummary> {
  await withoutJit(tx);
  const present = await presentSignals(tx, chain);
  const stale = OMISSION_CATALOG.stale_context.requires.every((s) =>
    present.has(s),
  )
    ? await staleContextAggregate(tx, chain, query)
    : null;
  const c6 =
    stale === null ? undefined : staleContextUnavailable(stale.coverage);
  const reasons = await kindReasons(tx, chain, present, c6);
  const counts = await sliceCounts(tx, chain, query, availableKinds(reasons));
  if (stale !== null) counts.set("stale_context", stale.stale);
  return {
    environmentId: chain.environmentId,
    range: { from: query.from, to: query.to },
    agentId: query.agent ?? null,
    kinds: OMISSION_KINDS.map((kind): OmissionKindSummary => {
      const spec = OMISSION_CATALOG[kind];
      const why = reasons.get(kind) ?? null;
      return {
        kind,
        label: spec.label,
        definition: spec.definition,
        status: why === null ? "available" : "unavailable",
        count: why === null ? (counts.get(kind) ?? 0) : null,
        reason: why?.reason ?? null,
        unlockedBy: why?.unlockedBy ?? null,
        partialReason:
          why === null && kind === "stale_context" && stale?.coverage.truncated
            ? STALE_CONTEXT_CAPPED_REASON
            : null,
      };
    }),
  };
}

// md5 is a short fingerprint that orders omissions in a keyset cursor; it protects nothing.
const md5 = (text: string): string =>
  // eslint-disable-next-line sonarjs/hashing -- not a security use: see above
  createHash("md5").update(text).digest("hex");

/** Keyset position of an omission: the turn (time as text, trace, turn span), the kind and the md5 of the subject. */
type Position = {
  at: string | null;
  trace: string;
  turn: string;
  kind: string;
  subject: string;
};

function encodePosition(p: Position): string {
  return Buffer.from(
    JSON.stringify([p.at, p.trace, p.turn, p.kind, p.subject]),
  ).toString("base64url");
}

function decodePosition(cursor: string): Position {
  const [at, trace, turn, kind, subject] = decodeJsonCursor(cursor);
  if (
    (at !== null && (typeof at !== "string" || !validCursorTime(at))) ||
    typeof trace !== "string" ||
    typeof turn !== "string" ||
    typeof kind !== "string" ||
    typeof subject !== "string"
  ) {
    throw validation([], "Invalid cursor");
  }
  return { at, trace, turn, kind, subject };
}

/** Slices of the list: the first one is a day wide and doubles, up to four days, while it finds nothing. */
const SLICE_START_SECONDS = 86_400;
const SLICE_MAX_SECONDS = 4 * 86_400;
/** Candidate reads one page may make before it returns a short page with the cursor of where it stopped. */
const MAX_SCANS = 6;

const boundsRow = z.object({
  lo: z.string().nullable(),
  hi: z.string().nullable(),
});

const candidateRow = z.object({
  trace_id: z.string(),
  turn_span: z.string().nullable(),
  at: z.string().nullable(),
});

/** The order inside one turn: kind, then the md5 of the subject. */
const afterInTurn = (o: Omission, p: Position): boolean =>
  o.kind > p.kind || (o.kind === p.kind && md5(o.subject) > p.subject);

/** `strict` leaves out the cursor turn itself; the first read of a page keeps it. */
interface Keyset {
  at: string | null;
  trace: string;
  turn: string;
  strict: boolean;
}

type Candidate = z.infer<typeof candidateRow>;

/** What the reads of one page share, and what they have found so far. */
interface PageScan {
  tx: Tx;
  chain: LedgerContext;
  query: OmissionsQuery;
  available: OmissionKind[];
  conditions: SQL[];
  chainWhere: SQL;
  after: Position | null;
  items: Omission[];
  positions: Position[];
  /** The position that says "everything from here down is still to read". */
  resume: Position | null;
  scans: number;
}

/** The order of the rows of one turn: kind, then the md5 of the subject. */
const byKindThenSubject = (a: Omission, b: Omission): number =>
  compareText(a.kind, b.kind) || (md5(a.subject) < md5(b.subject) ? -1 : 1);

/** True when `o` of the cursor turn comes at or before the cursor, so the page leaves it out. */
const beforeCursor = (
  after: Position | null,
  key: Position,
  o: Omission,
): boolean =>
  after !== null &&
  key.trace === after.trace &&
  key.turn === after.turn &&
  !afterInTurn(o, after);

/** The SQL that selects the candidate turns of the kinds that are available. */
function candidateConditions(available: readonly OmissionKind[]): SQL[] {
  const conditions: SQL[] = [];
  if (available.includes("no_retrieval"))
    conditions.push(sql`${NO_RETRIEVAL_CANDIDATE}`);
  if (
    available.includes("tool_failed") ||
    available.includes("retrieval_failed")
  )
    conditions.push(sql`t.has_failed`);
  if (available.includes("stale_context"))
    conditions.push(sql`t.has_retrieval`);
  return conditions;
}

/** The SQL that narrows the spans to the environment and the window of the query. */
function chainWhereOf(chain: LedgerContext, query: OmissionsQuery): SQL {
  return sql`s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId} and s.environment_id = ${chain.environmentId} and s.received_at >= ${query.from}::timestamptz and s.received_at < ${query.to}::timestamptz`;
}

/** The kinds the query asks for, split into the available ones and the unavailable ones with their reason. */
function splitKinds(
  reasons: KindReasons,
  only: OmissionKind | undefined,
): { available: OmissionKind[]; unavailable: UnavailableOmissionKind[] } {
  const unavailable: UnavailableOmissionKind[] = [];
  const available: OmissionKind[] = [];
  for (const [kind, why] of reasons) {
    if (only !== undefined && only !== kind) continue;
    if (why === null) available.push(kind);
    else unavailable.push({ kind, ...why });
  }
  return { available, unavailable };
}

const keysetOf = (k: Keyset | null, inSlice: boolean): SQL => {
  if (k === null) return sql``;
  const op = k.strict ? sql`<` : sql`<=`;
  if (k.at === null)
    return sql` and (t.trace_id, coalesce(t.turn_span, '')) ${op} (${k.trace}, ${k.turn})`;
  // In a dated slice every row has a start time: the tuple compares the whole position.
  return inSlice
    ? sql` and (t.started_at, t.trace_id, coalesce(t.turn_span, '')) ${op} (${k.at}::timestamptz, ${k.trace}, ${k.turn})`
    : sql``;
};

/** The keyset that continues strictly after a candidate. */
const keysetAfter = (tail: Candidate, at: string | null): Keyset => ({
  at,
  trace: tail.trace_id,
  turn: tail.turn_span ?? "",
  strict: true,
});

/**
 * A slice is a page read: `act` is narrowed to its traces and carries every column the CTEs read, so
 * nothing joins back to `span`. The slice joins CTEs (`turns`, `calls`, `trace_facts`) that the planner
 * estimates at one row; with nested loops on it scans each CTE once per row of the other (millions of
 * rows rejected at 30 days, and it never ends on a big slice). Nested loops are off for this statement
 * only: the joins are hash and merge joins on `trace_id`.
 */
async function candidatesOf(
  s: PageScan,
  traces: readonly string[],
  slice: SQL,
  keyset: Keyset | null,
): Promise<Candidate[]> {
  const rows = await withoutNestedLoops(s.tx, () =>
    dbOf(s.tx).execute(sql`
        with ${windowTurnCtes(s.chain, s.query, traces)}
        select t.trace_id, t.turn_span, t.started_at::text as at from tstat t
        where (${sql.join(s.conditions, sql` or `)})${agentFilter("t", s.query)} and ${slice}${keysetOf(keyset, true)}
        order by t.started_at desc nulls last, t.trace_id desc, coalesce(t.turn_span, '') desc
        limit 100`),
  );
  return rows.map((r) => candidateRow.parse(r));
}

/** The traces that have an activity span in the slice. */
async function tracesInSlice(s: PageScan, slice: SQL): Promise<string[]> {
  return (
    await dbOf(s.tx).execute(sql`
        select distinct s.trace_id from span s
        where ${s.chainWhere} and ${activityPredicate} and ${slice}`)
  ).map((r) => z.object({ trace_id: z.string() }).parse(r).trace_id);
}

/** Adds the rows of one turn to the page, after the cursor, until the page is one row over full. */
function addTurnRows(s: PageScan, key: Position, rows: Omission[]): void {
  for (const o of rows) {
    if (beforeCursor(s.after, key, o)) continue;
    if (s.items.length > s.query.limit) break;
    s.items.push(o);
    s.positions.push({ ...key, kind: o.kind, subject: md5(o.subject) });
  }
}

/**
 * Reads the turns of `cands` and adds their omissions to the page. The turns arrive newest first,
 * so the page is in order; the turn of the cursor keeps only the rows after it.
 */
async function takeCandidates(
  s: PageScan,
  cands: readonly Candidate[],
): Promise<void> {
  const traces = await loadDetailTraces(
    s.tx,
    s.chain,
    cands.map((c) => c.trace_id),
  );
  const views = cands.flatMap((c) => {
    const trace = traces.get(c.trace_id);
    if (trace === undefined) return [];
    const v = turnViewsOf(trace).find(
      (x) => x.key.spanId === (c.turn_span ?? x.key.spanId),
    );
    return v === undefined ? [] : [{ v, c }];
  });
  const found = await omissionsOfTurns(
    s.tx,
    s.chain,
    views.map((x) => x.v),
    s.available,
  );
  for (const { v, c } of views) {
    const key: Position = {
      at: c.at,
      trace: c.trace_id,
      turn: v.key.spanId,
      kind: "",
      subject: "",
    };
    addTurnRows(s, key, (found.get(v.ref) ?? []).sort(byKindThenSubject));
  }
}

/** Reads the candidates of one dated slice, batch by batch, until the page is full or the budget is spent. */
async function readSlice(
  s: PageScan,
  lo: string,
  hi: string,
  first: Keyset | null,
): Promise<void> {
  const slice = sql`t.started_at >= ${lo}::timestamptz and t.started_at < ${hi}::timestamptz`;
  const traces = await tracesInSlice(
    s,
    sql`s.started_at >= ${lo}::timestamptz and s.started_at < ${hi}::timestamptz`,
  );
  let keyset = first;
  while (traces.length > 0) {
    const cands = await candidatesOf(s, traces, slice, keyset);
    s.scans++;
    if (cands.length > 0) await takeCandidates(s, cands);
    if (cands.length < 100 || s.items.length > s.query.limit) break;
    const tail = cands[cands.length - 1]!;
    if (s.scans >= MAX_SCANS) {
      // Budget spent inside a slice: the cursor is the last turn read, with no row after it.
      s.resume = {
        at: tail.at,
        trace: tail.trace_id,
        turn: tail.turn_span ?? "",
        kind: "\uffff",
        subject: "",
      };
      break;
    }
    keyset = keysetAfter(tail, tail.at);
  }
}

/** Walks the dated turns, newest slice first; the slice doubles while it finds nothing. */
async function scanDated(
  s: PageScan,
  range: { lo: string; hi: string },
): Promise<void> {
  const { after } = s;
  // The first slice ends just after the cursor (the cursor turn is read again for its later rows).
  const [start] = await dbOf(s.tx).execute(
    sql`select (${after?.at ?? range.hi}::timestamptz + interval '1 microsecond')::text as hi`,
  );
  let hi = z.object({ hi: z.string() }).parse(start).hi;
  let width = SLICE_START_SECONDS;
  let keyset: Keyset | null =
    after === null || after.at === null
      ? null
      : { at: after.at, trace: after.trace, turn: after.turn, strict: false };
  while (s.items.length <= s.query.limit) {
    const [floor] = await dbOf(s.tx).execute(
      sql`select (${hi}::timestamptz <= ${range.lo}::timestamptz) as done`,
    );
    if (z.object({ done: z.boolean() }).parse(floor).done) break;
    if (s.scans >= MAX_SCANS) {
      s.resume = { at: hi, trace: "", turn: "", kind: "", subject: "" };
      break;
    }
    const [lowRow] = await dbOf(s.tx).execute(
      sql`select (${hi}::timestamptz - ${width}::float8 * interval '1 second')::text as lo`,
    );
    const lo = z.object({ lo: z.string() }).parse(lowRow).lo;
    await readSlice(s, lo, hi, keyset);
    if (s.items.length > s.query.limit || s.resume !== null) break;
    hi = lo;
    keyset = null;
    width = Math.min(width * 2, SLICE_MAX_SECONDS);
  }
}

/** Walks the turns with no start time, which come last. */
async function scanUndated(s: PageScan): Promise<void> {
  const { after } = s;
  let keyset: Keyset | null =
    after !== null && after.at === null
      ? { at: null, trace: after.trace, turn: after.turn, strict: false }
      : null;
  const slice = sql`t.started_at is null`;
  const traces = await tracesInSlice(s, sql`s.started_at is null`);
  while (traces.length > 0 && s.items.length <= s.query.limit) {
    const cands = await candidatesOf(s, traces, slice, keyset);
    if (cands.length > 0) await takeCandidates(s, cands);
    if (cands.length < 100) break;
    keyset = keysetAfter(cands[cands.length - 1]!, null);
  }
}

/**
 * Omissions of the environment `chain`, newest turn first (turn time, trace, turn span, then kind and
 * subject), filtered by kind, window and agent. Unavailable kinds are left out and listed apart. The
 * candidate turns come from SQL (`tstat`); each is then read from its labelled trace, so the rows
 * are exact. One call reads at most {@link MAX_SCANS} candidate batches; when they run out it returns the
 * items found with the cursor of where it stopped (a short page, never a lost one).
 */
export async function listOmissions(
  tx: Tx,
  chain: LedgerContext,
  query: OmissionsQuery,
): Promise<OmissionPage> {
  await withoutJit(tx);
  const present = await presentSignals(tx, chain);
  const c6 = await scopeStaleContext(
    tx,
    chain,
    query,
    present,
    query.kind === undefined || query.kind === "stale_context",
  );
  const reasons = await kindReasons(tx, chain, present, c6);
  const { available, unavailable } = splitKinds(reasons, query.kind);
  if (available.length === 0)
    return { items: [], nextCursor: null, unavailable };
  const s: PageScan = {
    tx,
    chain,
    query,
    available,
    conditions: candidateConditions(available),
    chainWhere: chainWhereOf(chain, query),
    after: query.cursor === undefined ? null : decodePosition(query.cursor),
    items: [],
    positions: [],
    resume: null,
    scans: 0,
  };
  // Narrow first: the list walks the window by SLICES of turn start time, newest first. A slice
  // reads the traces that have an activity span in it, completes them (the whole trace inside the
  // window) and keeps the turns that start in the slice, so no turn is read twice and the cost of
  // one slice does not depend on the size of the window. The slice doubles while it finds nothing.
  const [bounds] = await dbOf(tx).execute(sql`
    select min(s.started_at)::text as lo, max(s.started_at)::text as hi from span s
    where ${s.chainWhere} and ${activityPredicate}`);
  const range = boundsRow.parse(bounds ?? { lo: null, hi: null });
  const inDatedStage = s.after === null || s.after.at !== null;
  if (inDatedStage && range.hi !== null && range.lo !== null) {
    await scanDated(s, { lo: range.lo, hi: range.hi });
  }
  // Turns with no start time come last.
  if (s.resume === null && s.items.length <= query.limit) await scanUndated(s);
  const page = s.items.slice(0, query.limit);
  const lastOnPage = s.positions[page.length - 1];
  // A full page continues after its last row. A page cut short by the slice budget continues at
  // the slice where the read stopped: a short page is fine, a lost page is not.
  const nextPosition =
    s.items.length > query.limit && lastOnPage !== undefined
      ? lastOnPage
      : s.resume;
  return {
    items: page,
    nextCursor: nextPosition === null ? null : encodePosition(nextPosition),
    unavailable,
  };
}
