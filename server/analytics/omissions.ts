/**
 * Omissions (M07 T7): what a turn shows it lacks, read from the `omission` view (migration 0025,
 * derived tables only). A kind whose signals are missing in the environment is `unavailable` with
 * the reason, never 0, and its rows are hidden (without the signals they would be false). Pure
 * function of the database: the caller opens the tenant transaction (`withTenant`, with the project).
 */
import {
  and,
  asc,
  count,
  desc,
  eq,
  getViewSelectedFields,
  inArray,
  isNotNull,
  sql,
  type SQL,
} from "drizzle-orm";
import type { PgColumn } from "drizzle-orm/pg-core";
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
import type { OmissionCounts } from "#shared/agent-read";
import type { SignalId } from "#shared/capabilities";
import {
  C6_REASON_CODES,
  LINEAGE_REASON_TEXT,
  c6Unavailable,
} from "#shared/lineage";
import type { MetricsQuery, Unavailable } from "#shared/metrics";
import {
  c6Aggregate,
  c6Availability,
  type C6Scope,
  withoutJit,
} from "./lineage";
import { anyRetrievalCall, presentSignals, unavailableWhy } from "./metrics";
import { sliceFilters } from "./slice";
import { conversation, turn } from "../db/schema";
import { omission } from "./views";
import type { LedgerContext } from "../ledger";
import { decodeJsonCursor, validCursorTime } from "../utils/page";
import { MemoKey } from "../utils/tx-memo";
import type { TenantTx } from "../utils/tenant";

/** The reason of each kind, null when it is available. */
type KindReasons = Map<OmissionKind, Unavailable | null>;

/**
 * Why each kind is unavailable, null when it is available. `c6` says whether C6 has a known item
 * in the scope of the call: `undefined` when the scope was not checked (the kind is then judged
 * by its signals alone), a reason when no item is known, null when some is.
 */
async function kindReasons(
  tx: TenantTx,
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
      return [kind, base ?? (spec.needsKnownC6 === true ? (c6 ?? null) : null)];
    }),
  );
}

/**
 * Whether C6 can be shown for `stale_context` in the scope: undefined when the kind is not wanted
 * or lacks its signals (judged by the signals alone), null when some item is known, else why not.
 */
async function scopeC6(
  tx: TenantTx,
  chain: LedgerContext,
  scope: C6Scope,
  present: ReadonlySet<SignalId>,
  wanted = true,
): Promise<Unavailable | null | undefined> {
  const spec = OMISSION_CATALOG.stale_context;
  if (!wanted || spec.requires.some((s) => !present.has(s))) return undefined;
  return c6Availability(tx, chain, scope);
}

/** Rows that count: low-confidence omissions are listed (list, turn detail) but never counted (counters, Health). */
export const countedOmission = eq(omission.confidence, "high");

/** md5 of the subject: the last tie-break of the order and of the cursor, so the cursor stays small. */
const subjectKey = sql<string>`md5(${omission.subject})`;

/** Rows of the view that match `where`, newest first (time, turn, kind, subject). */
function selectRows(tx: TenantTx, where: SQL[], limit?: number) {
  const query = tx
    .select({
      ...getViewSelectedFields(omission),
      // Text of the exact timestamp: the cursor must not lose the microseconds.
      occurredAtText: sql<string>`${omission.occurredAt}::text`,
      subjectMd5: subjectKey,
      turnRef: turn.ref,
      conversationRef: conversation.ref,
    })
    .from(omission)
    .innerJoin(turn, eq(turn.id, omission.turnId))
    .leftJoin(conversation, eq(conversation.id, omission.conversationId))
    .where(and(...where))
    .orderBy(
      desc(omission.occurredAt),
      desc(omission.turnId),
      asc(omission.kind),
      asc(subjectKey),
    );
  return limit === undefined ? query : query.limit(limit);
}

type OmissionRow = Awaited<ReturnType<typeof selectRows>>[number];

/** The text of a row: the C6 sentence for `stale_context`, the view's text for the other kinds. */
function staleReason(kind: OmissionKind, row: OmissionRow): string {
  if (kind !== "stale_context") return row.reason;
  const code = C6_REASON_CODES.find((c) => c === row.reasonCode);
  return code === undefined ? row.reason : LINEAGE_REASON_TEXT[code];
}

/** Wire form of a row of the view; the kind is checked against the catalog. */
function toOmission(row: OmissionRow): Omission {
  const kind = OMISSION_KINDS.find((k) => k === row.kind);
  if (kind === undefined) throw new Error(`unknown omission kind ${row.kind}`);
  return {
    turnId: row.turnId,
    turnRef: row.turnRef,
    conversationId: row.conversationId,
    conversationRef: row.conversationRef,
    agentId: row.agentId,
    occurredAt: row.occurredAt.toISOString(),
    kind,
    subject: row.subject,
    reasonCode: row.reasonCode,
    // The reason of a stale item is the sentence of its C6 code, as the lineage shows it.
    reason: staleReason(kind, row),
    confidence: row.confidence,
    evidence: {
      toolCallIds: row.toolCallIds,
      contextItemIds: row.contextItemIds,
      evidenceIds: row.evidenceIds,
    },
  };
}

/** Keyset position (time as the database prints it, turn, kind, md5 of the subject) of the last row of a page. */
function encodeCursor(row: OmissionRow): string {
  return Buffer.from(
    JSON.stringify([row.occurredAtText, row.turnId, row.kind, row.subjectMd5]),
  ).toString("base64url");
}

/** Filter for the rows after the cursor; throws 400 on a cursor that is not from `encodeCursor`. */
function afterCursor(cursor: string): SQL {
  const [time, turnId, kind, subjectMd5] = decodeJsonCursor(cursor);
  if (
    typeof time !== "string" ||
    !validCursorTime(time) ||
    typeof turnId !== "number" ||
    !Number.isSafeInteger(turnId) ||
    !OMISSION_KINDS.some((k) => k === kind) ||
    typeof subjectMd5 !== "string" ||
    !/^[0-9a-f]{32}$/.test(subjectMd5)
  ) {
    throw createError({ statusCode: 400, statusMessage: "Invalid cursor" });
  }
  const at = sql`${time}::timestamptz`;
  return sql`(${omission.occurredAt} < ${at} or (${omission.occurredAt} = ${at} and (${omission.turnId} < ${turnId} or (${omission.turnId} = ${turnId} and (${omission.kind}, ${subjectKey}) > (${kind}, ${subjectMd5}))))) `;
}

/**
 * Omissions of the environment `chain`, newest first, filtered by kind, event time of the turn
 * (`from` inclusive, `to` exclusive) and agent. Unavailable kinds are left out and listed apart.
 */
export async function listOmissions(
  tx: TenantTx,
  chain: LedgerContext,
  query: OmissionsQuery,
): Promise<OmissionPage> {
  await withoutJit(tx);
  const present = await presentSignals(tx, chain);
  const c6 = await scopeC6(
    tx,
    chain,
    query,
    present,
    query.kind === undefined || query.kind === "stale_context",
  );
  const reasons = await kindReasons(tx, chain, present, c6);
  const unavailable: UnavailableOmissionKind[] = [];
  const available: OmissionKind[] = [];
  for (const [kind, why] of reasons) {
    if (query.kind !== undefined && query.kind !== kind) continue;
    if (why === null) available.push(kind);
    else unavailable.push({ kind, ...why });
  }
  if (available.length === 0) {
    return { items: [], nextCursor: null, unavailable };
  }
  const rows = await selectRows(
    tx,
    [
      ...sliceFilters(omission, chain, query),
      inArray(omission.kind, available),
      ...(query.cursor === undefined ? [] : [afterCursor(query.cursor)]),
    ],
    query.limit + 1,
  );
  const page = rows.slice(0, query.limit);
  const last = page.at(-1);
  return {
    items: page.map(toOmission),
    nextCursor: rows.length > query.limit && last ? encodeCursor(last) : null,
    unavailable,
  };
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

/**
 * Count per kind in the slice; every kind is listed, an unavailable one with its reason and no
 * count. `stale_context` is counted by the aggregate path (each distinct item evaluated once),
 * the other kinds from the view.
 */
export async function omissionSummary(
  tx: TenantTx,
  chain: LedgerContext,
  query: MetricsQuery,
): Promise<OmissionSummary> {
  await withoutJit(tx);
  const present = await presentSignals(tx, chain);
  const stale = OMISSION_CATALOG.stale_context.requires.every((s) =>
    present.has(s),
  )
    ? await c6Aggregate(tx, chain, query)
    : null;
  const c6 = stale === null ? undefined : c6Unavailable(stale.coverage);
  const reasons = await kindReasons(tx, chain, present, c6);
  const fromView = availableKinds(reasons).filter((k) => k !== "stale_context");
  const counts = new Map<OmissionKind, number>(
    fromView.length === 0
      ? []
      : (
          await tx
            .select({ kind: omission.kind, n: count() })
            .from(omission)
            .where(
              and(
                ...sliceFilters(omission, chain, query),
                inArray(omission.kind, fromView),
                countedOmission,
              ),
            )
            .groupBy(omission.kind)
        ).flatMap((r) => {
          const kind = OMISSION_KINDS.find((k) => k === r.kind);
          return kind === undefined ? [] : [[kind, r.n] as const];
        }),
  );
  if (stale !== null) counts.set("stale_context", stale.stale);
  return {
    environmentId: chain.environmentId,
    range: { from: query.from ?? null, to: query.to ?? null },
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
      };
    }),
  };
}

/** Omissions of one turn (available kinds only, in the order of the list) and the kinds left out with their reason. */
export async function turnOmissions(
  tx: TenantTx,
  chain: LedgerContext,
  turnId: number,
): Promise<{ omissions: Omission[]; unavailable: UnavailableOmissionKind[] }> {
  const [, present, hasRetrieval] = await Promise.all([
    withoutJit(tx),
    presentSignals(tx, chain),
    anyRetrievalCall(tx, chain),
  ]);
  const c6 = await scopeC6(tx, chain, { turnId }, present);
  const reasons = await kindReasons(tx, chain, present, c6, hasRetrieval);
  const available = availableKinds(reasons);
  const unavailable = unavailableKinds(reasons);
  if (available.length === 0) return { omissions: [], unavailable };
  const rows = await selectRows(tx, [
    ...sliceFilters(omission, chain, {}),
    eq(omission.turnId, turnId),
    inArray(omission.kind, available),
  ]);
  return { omissions: rows.map(toOmission), unavailable };
}

const kindsMemo = new MemoKey<{
  available: OmissionKind[];
  unavailable: UnavailableOmissionKind[];
}>();

/**
 * The omission kinds the environment can compute for conversations (signals present; stale needs
 * a known C6 somewhere) and those it cannot, with their reason. A kind that is not available is
 * "n/a", never a count of 0.
 */
export function conversationOmissionKinds(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<{
  available: OmissionKind[];
  unavailable: UnavailableOmissionKind[];
}> {
  // Read once per transaction. Exact in a snapshot; the call sites that are READ COMMITTED
  // (conversation turns) accept that the signals are those of the first read of the request.
  return kindsMemo.run(tx, chain.environmentId, async () => {
    const [, present, hasRetrieval] = await Promise.all([
      withoutJit(tx),
      presentSignals(tx, chain),
      anyRetrievalCall(tx, chain),
    ]);
    const c6 = await scopeC6(tx, chain, {}, present);
    const reasons = await kindReasons(tx, chain, present, c6, hasRetrieval);
    return {
      available: availableKinds(reasons),
      unavailable: unavailableKinds(reasons),
    };
  });
}

/** `column in (conversations with an omission of kinds)`; the view runs once, see `withOmissionConversations`. */
export function conversationHasOmission(
  tx: TenantTx,
  chain: LedgerContext,
  kinds: readonly OmissionKind[],
  conversationId: PgColumn,
): SQL {
  return sql`${conversationId} in (${withOmissionConversations(tx, chain, kinds)} select conversation_id from m)`;
}

/**
 * The `with m as materialized (...)` head of a query over (conversation_id, kind) of the omissions
 * of `kinds`. MATERIALIZED, so the view is computed once: left to the planner, a semi join or a
 * join re-evaluates the whole view for every conversation it tests.
 */
export function withOmissionConversations(
  tx: TenantTx,
  chain: LedgerContext,
  kinds: readonly OmissionKind[],
): SQL {
  const rows = tx
    .select({
      conversationId: omission.conversationId,
      kind: omission.kind,
    })
    .from(omission)
    .where(
      and(
        ...sliceFilters(omission, chain, {}),
        inArray(omission.kind, [...kinds]),
        countedOmission,
        isNotNull(omission.conversationId),
      ),
    );
  return sql`with m as materialized (${rows})`;
}

/**
 * Omissions per turn and kind among `turnIds`, for the `available` kinds only. A turn or kind
 * missing from the result has none.
 */
export async function turnOmissionCounts(
  tx: TenantTx,
  chain: LedgerContext,
  turnIds: number[],
  available: readonly OmissionKind[],
): Promise<Map<number, Map<OmissionKind, number>>> {
  const byTurn = new Map<number, Map<OmissionKind, number>>();
  if (turnIds.length === 0 || available.length === 0) return byTurn;
  const rows = await tx
    .select({ turnId: omission.turnId, kind: omission.kind, n: count() })
    .from(omission)
    .where(
      and(
        ...sliceFilters(omission, chain, {}),
        inArray(omission.turnId, turnIds),
        inArray(omission.kind, [...available]),
        countedOmission,
      ),
    )
    .groupBy(omission.turnId, omission.kind);
  for (const r of rows) {
    const kind = OMISSION_KINDS.find((k) => k === r.kind);
    if (r.turnId === null || kind === undefined) continue;
    const kinds = byTurn.get(r.turnId) ?? new Map();
    kinds.set(kind, r.n);
    byTurn.set(r.turnId, kinds);
  }
  return byTurn;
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

/**
 * Omissions per conversation and kind among `conversationIds`, for the `available` kinds only.
 * A conversation or kind missing from the result has none.
 */
export async function conversationOmissionCounts(
  tx: TenantTx,
  chain: LedgerContext,
  conversationIds: number[],
  available: readonly OmissionKind[],
): Promise<Map<number, Map<OmissionKind, number>>> {
  const byConversation = new Map<number, Map<OmissionKind, number>>();
  if (conversationIds.length === 0 || available.length === 0) {
    return byConversation;
  }
  const rows = await tx
    .select({
      conversationId: omission.conversationId,
      kind: omission.kind,
      n: count(),
    })
    .from(omission)
    .where(
      and(
        ...sliceFilters(omission, chain, {}),
        inArray(omission.conversationId, conversationIds),
        inArray(omission.kind, [...available]),
        countedOmission,
      ),
    )
    .groupBy(omission.conversationId, omission.kind);
  for (const r of rows) {
    const kind = OMISSION_KINDS.find((k) => k === r.kind);
    if (r.conversationId === null || kind === undefined) continue;
    const kinds = byConversation.get(r.conversationId) ?? new Map();
    kinds.set(kind, r.n);
    byConversation.set(r.conversationId, kinds);
  }
  return byConversation;
}
