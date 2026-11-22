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
import type { MetricsQuery } from "#shared/metrics";
import { anyRetrievalCall, presentSignals, unavailableReason } from "./metrics";
import { sliceFilters } from "./slice";
import { omission } from "./views";
import type { LedgerContext } from "../ledger";
import { decodeJsonCursor, validCursorTime } from "../utils/page";
import type { TenantTx } from "../utils/tenant";

/** Why each kind is unavailable in the environment, null when it is available. */
async function kindReasons(
  tx: TenantTx,
  chain: LedgerContext,
  known?: ReadonlySet<SignalId>,
): Promise<Map<OmissionKind, string | null>> {
  const present = known ?? (await presentSignals(tx, chain));
  const hasRetrieval = await anyRetrievalCall(tx, chain);
  return new Map(
    OMISSION_KINDS.map((kind) => [
      kind,
      unavailableReason(OMISSION_CATALOG[kind], present, hasRetrieval),
    ]),
  );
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
    reason: row.reason,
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
  const reasons = await kindReasons(tx, chain);
  const unavailable: UnavailableOmissionKind[] = [];
  const available: OmissionKind[] = [];
  for (const [kind, reason] of reasons) {
    if (query.kind !== undefined && query.kind !== kind) continue;
    if (reason === null) available.push(kind);
    else unavailable.push({ kind, reason });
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
function unavailableKinds(
  reasons: ReadonlyMap<OmissionKind, string | null>,
): UnavailableOmissionKind[] {
  return OMISSION_KINDS.flatMap((kind) => {
    const reason = reasons.get(kind) ?? null;
    return reason === null ? [] : [{ kind, reason }];
  });
}

/** The kinds with no reason against them. */
function availableKinds(
  reasons: ReadonlyMap<OmissionKind, string | null>,
): OmissionKind[] {
  return OMISSION_KINDS.filter((k) => reasons.get(k) === null);
}

/** Count per kind in the slice; every kind is listed, an unavailable one with its reason and no count. */
export async function omissionSummary(
  tx: TenantTx,
  chain: LedgerContext,
  query: MetricsQuery,
): Promise<OmissionSummary> {
  const reasons = await kindReasons(tx, chain);
  const counts = new Map(
    (
      await tx
        .select({ kind: omission.kind, n: count() })
        .from(omission)
        .where(
          and(
            ...sliceFilters(omission, chain, query),
            inArray(omission.kind, availableKinds(reasons)),
          ),
        )
        .groupBy(omission.kind)
    ).map((r) => [r.kind, r.n]),
  );
  return {
    environmentId: chain.environmentId,
    range: { from: query.from ?? null, to: query.to ?? null },
    agentId: query.agent ?? null,
    kinds: OMISSION_KINDS.map((kind): OmissionKindSummary => {
      const spec = OMISSION_CATALOG[kind];
      const reason = reasons.get(kind) ?? null;
      return {
        kind,
        label: spec.label,
        definition: spec.definition,
        status: reason === null ? "available" : "unavailable",
        count: reason === null ? (counts.get(kind) ?? 0) : null,
        reason,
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
  const reasons = await kindReasons(tx, chain);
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
