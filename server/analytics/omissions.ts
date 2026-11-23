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
  sql,
  type SQL,
} from "drizzle-orm";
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
import {
  C6_REASON_CODES,
  LINEAGE_REASON_TEXT,
  c6Unavailable,
} from "#shared/lineage";
import type { MetricsQuery, Unavailable } from "#shared/metrics";
import {
  c6Aggregate,
  sliceHasKnownC6,
  turnKnownC6,
  withoutJit,
  type C6Aggregate,
} from "./lineage";
import { anyRetrievalCall, presentSignals, unavailableWhy } from "./metrics";
import { sliceFilters } from "./slice";
import { omission } from "./views";
import type { LedgerContext } from "../ledger";
import { decodeJsonCursor, validCursorTime } from "../utils/page";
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
): Promise<KindReasons> {
  const present = known ?? (await presentSignals(tx, chain));
  const hasRetrieval = await anyRetrievalCall(tx, chain);
  return new Map(
    OMISSION_KINDS.map((kind) => {
      const spec = OMISSION_CATALOG[kind];
      const base = unavailableWhy(spec, present, hasRetrieval);
      return [kind, base ?? (spec.needsKnownC6 === true ? (c6 ?? null) : null)];
    }),
  );
}

/** C6 of the slice when `stale_context` can be shown in it (signals present, kind wanted); else nothing to check. */
async function sliceC6(
  tx: TenantTx,
  chain: LedgerContext,
  query: Pick<MetricsQuery, "from" | "to" | "agent">,
  present: ReadonlySet<SignalId>,
  wanted: boolean,
  cheap = false,
): Promise<{
  aggregate: C6Aggregate | null;
  c6: Unavailable | null | undefined;
}> {
  const spec = OMISSION_CATALOG.stale_context;
  if (!wanted || spec.requires.some((s) => !present.has(s))) {
    return { aggregate: null, c6: undefined };
  }
  // A list only needs to know whether some item is known: stop at the first one, and pay for the
  // full aggregate (to say why) only when none is.
  if (cheap && (await sliceHasKnownC6(tx, chain, query))) {
    return { aggregate: null, c6: null };
  }
  const aggregate = await c6Aggregate(tx, chain, query);
  return { aggregate, c6: c6Unavailable(aggregate.coverage) };
}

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
    })
    .from(omission)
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
    conversationId: row.conversationId,
    agentId: row.agentId,
    occurredAt: row.occurredAt.toISOString(),
    kind,
    subject: row.subject,
    reasonCode: row.reasonCode,
    // The reason of a stale item is the sentence of its C6 code, as the lineage shows it.
    reason: staleReason(kind, row),
    evidence: {
      toolCallIds: row.toolCallIds,
      contextItemIds: row.contextItemIds,
      usageAssessmentIds: row.usageAssessmentIds,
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
  const { c6 } = await sliceC6(
    tx,
    chain,
    query,
    present,
    query.kind === undefined || query.kind === "stale_context",
    true,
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
  const { aggregate, c6 } = await sliceC6(tx, chain, query, present, true);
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
              ),
            )
            .groupBy(omission.kind)
        ).flatMap((r) => {
          const kind = OMISSION_KINDS.find((k) => k === r.kind);
          return kind === undefined ? [] : [[kind, r.n] as const];
        }),
  );
  if (aggregate !== null) counts.set("stale_context", aggregate.stale);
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

/** Whether C6 has a known item in the turn: undefined when `stale_context` lacks its signals (not checked). */
async function turnC6(
  tx: TenantTx,
  chain: LedgerContext,
  turnId: number,
  present: ReadonlySet<SignalId>,
): Promise<Unavailable | null | undefined> {
  if (OMISSION_CATALOG.stale_context.requires.some((s) => !present.has(s))) {
    return undefined;
  }
  if ((await turnKnownC6(tx, chain, turnId)) > 0) return null;
  return {
    reason: "No item of this turn has a known source state (C6)",
    unlockedBy: null,
  };
}

/** Omissions of one turn (available kinds only, in the order of the list) and the kinds left out with their reason. */
export async function turnOmissions(
  tx: TenantTx,
  chain: LedgerContext,
  turnId: number,
): Promise<{ omissions: Omission[]; unavailable: UnavailableOmissionKind[] }> {
  await withoutJit(tx);
  const present = await presentSignals(tx, chain);
  const c6 = await turnC6(tx, chain, turnId, present);
  const reasons = await kindReasons(tx, chain, present, c6);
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

/**
 * Omissions per conversation among `conversationIds`, summed over the kinds the environment can
 * compute, and the kinds it cannot (with their reason). `total` is null when no kind is available;
 * with some kinds unavailable it is a partial count, which the caller must say. `present` are the
 * signals already read by the caller.
 */
export async function conversationOmissionCounts(
  tx: TenantTx,
  chain: LedgerContext,
  conversationIds: number[],
  present: ReadonlySet<SignalId>,
): Promise<{
  total: Map<number, number> | null;
  unavailable: UnavailableOmissionKind[];
}> {
  // `stale_context` is judged by its signals alone here: the count of a conversation is already
  // partial by contract, and checking C6 for the whole environment would cost a full pass.
  await withoutJit(tx);
  const reasons = await kindReasons(tx, chain, present);
  const available = availableKinds(reasons);
  const unavailable = unavailableKinds(reasons);
  if (available.length === 0) return { total: null, unavailable };
  const total = new Map<number, number>();
  if (conversationIds.length === 0) return { total, unavailable };
  const rows = await tx
    .select({ conversationId: omission.conversationId, n: count() })
    .from(omission)
    .where(
      and(
        ...sliceFilters(omission, chain, {}),
        inArray(omission.conversationId, conversationIds),
        inArray(omission.kind, available),
      ),
    )
    .groupBy(omission.conversationId);
  for (const r of rows) {
    if (r.conversationId !== null) total.set(r.conversationId, r.n);
  }
  return { total, unavailable };
}
