/**
 * Lineage of the context items of a turn (M12): C4 validity and C6 source state at the time of
 * each retrieval, read from the SQL view `context_item_lineage` (migration 0030, derived tables
 * only, `security_invoker`). Computed at read time with no cache: an observer event that arrives
 * late changes the verdict of the next call. Pure function of the database: the caller opens the
 * tenant transaction (`withTenant`, with the project).
 */
import { and, asc, eq, inArray, sql } from "drizzle-orm";
import { MAX_ITEMS_PER_CALL } from "#shared/agent-read";
import {
  C6_REASON_STATE,
  LINEAGE_REASON_TEXT,
  type ItemLineage,
  type TurnLineage,
} from "#shared/lineage";
import { contextItem, toolCall, turn } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { contextItemLineage as view } from "./views";

/** Lineage of every context item of the turn, in call and rank order (null for a turn that is not in the environment). */
export async function turnLineage(
  tx: TenantTx,
  chain: LedgerContext,
  turnId: number,
): Promise<TurnLineage | null> {
  const [found] = await tx
    .select({ id: turn.id })
    .from(turn)
    .where(
      and(
        eq(turn.tenantId, chain.tenantId),
        eq(turn.projectId, chain.projectId),
        eq(turn.environmentId, chain.environmentId),
        eq(turn.id, turnId),
      ),
    );
  if (found === undefined) return null;
  // The first MAX + 1 items of each call by rank (as the turn detail): the extra one only
  // signals truncation, and the view is evaluated for the kept items only.
  const kept = await tx.execute<{ id: string; pos: string }>(sql`
    select id, pos from (
      select ci.id, row_number() over (partition by ci.tool_call_id order by ci.rank, ci.id) as pos
      from ${contextItem} ci join ${toolCall} tc on tc.id = ci.tool_call_id
      where tc.turn_id = ${turnId}) ranked
    where pos <= ${MAX_ITEMS_PER_CALL + 1}`);
  const truncated = kept.some((k) => Number(k.pos) > MAX_ITEMS_PER_CALL);
  const ids = kept
    .filter((k) => Number(k.pos) <= MAX_ITEMS_PER_CALL)
    .map((k) => Number(k.id));
  if (ids.length === 0) return { turnId, items: [], truncated };
  const rows = await tx
    .select()
    .from(view)
    .where(
      and(
        eq(view.tenantId, chain.tenantId),
        eq(view.projectId, chain.projectId),
        eq(view.environmentId, chain.environmentId),
        eq(view.turnId, turnId),
        inArray(view.contextItemId, ids),
      ),
    )
    .orderBy(asc(view.toolCallId), asc(view.rank), asc(view.contextItemId));
  const items = rows.map((r): ItemLineage => {
    if (C6_REASON_STATE[r.sourceReasonCode] !== r.sourceState) {
      throw new Error(
        `context_item_lineage: reason ${r.sourceReasonCode} does not give state ${r.sourceState}`,
      );
    }
    return {
      contextItemId: r.contextItemId,
      toolCallId: r.toolCallId,
      rank: r.rank,
      kind: r.kind,
      ref: r.itemRef,
      t: r.t === null ? null : new Date(r.t).toISOString(),
      tOrigin: r.tOrigin,
      validity: r.validity,
      validityReasonCode: r.validityReasonCode,
      validityReason: LINEAGE_REASON_TEXT[r.validityReasonCode],
      sourceState: r.sourceState,
      sourceReasonCode: r.sourceReasonCode,
      sourceReason: LINEAGE_REASON_TEXT[r.sourceReasonCode],
      published: {
        sourceName: r.sourceName,
        hash: r.publishedHash,
        version: r.publishedVersion,
        level: r.publishedLevel,
      },
      hashOrigin: r.hashOrigin,
      confidence: r.confidence,
      indexNames: r.indexNames,
      indexEventIds: r.indexEventIds,
      sourceEventIds: r.sourceEventIds,
      evidenceIds: [
        ...new Set([...r.indexEvidenceIds, ...r.sourceEvidenceIds]),
      ].sort((a, b) => a - b),
    };
  });
  return { turnId, items, truncated };
}
