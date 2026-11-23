/**
 * Usage verdicts of one turn (M08): the `lexical-overlap-v1` assessments read from
 * `usage_assessment` by the turn index, with the same rules as M8 and the omission view (only
 * assessments linked to a retrieved item are items; the turn is complete only when every
 * assessment is). Pure function of the database: the caller opens the tenant transaction.
 */
import { and, asc, eq } from "drizzle-orm";
import {
  USAGE_METHOD,
  type ItemUsage,
  type TurnUsage,
} from "#shared/agent-read";
import { usageAssessment } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { presentSignals } from "./metrics";

/** Usage of the turn; null when the environment has no S7, an empty assessment when the turn has none. */
export async function turnUsage(
  tx: TenantTx,
  chain: LedgerContext,
  turnId: number,
): Promise<TurnUsage | null> {
  if (!(await presentSignals(tx, chain)).has("S7")) return null;
  const rows = await tx
    .select({
      itemRef: usageAssessment.itemRef,
      contextItemId: usageAssessment.contextItemId,
      score: usageAssessment.score,
      threshold: usageAssessment.threshold,
      used: usageAssessment.used,
      complete: usageAssessment.complete,
    })
    .from(usageAssessment)
    .where(
      and(
        eq(usageAssessment.tenantId, chain.tenantId),
        eq(usageAssessment.projectId, chain.projectId),
        eq(usageAssessment.environmentId, chain.environmentId),
        eq(usageAssessment.turnId, turnId),
        eq(usageAssessment.scoringMethod, USAGE_METHOD),
      ),
    )
    .orderBy(asc(usageAssessment.id));
  const items = new Map<string, ItemUsage>();
  for (const r of rows) {
    if (r.score === null || r.contextItemId === null) continue;
    const prior = items.get(r.itemRef);
    items.set(r.itemRef, {
      ref: r.itemRef,
      used: (prior?.used ?? false) || r.used,
      overlap: Math.max(prior?.overlap ?? 0, r.score),
    });
  }
  return {
    method: USAGE_METHOD,
    threshold: rows.find((r) => r.threshold !== null)?.threshold ?? null,
    assessments: rows.length,
    complete: rows.length > 0 && rows.every((r) => r.complete === true),
    items: [...items.values()],
  };
}
