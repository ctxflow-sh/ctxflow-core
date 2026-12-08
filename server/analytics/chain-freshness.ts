/**
 * Freshness of the chain of an item at the time it was read: the verdict of the chain and the
 * failed steps of the runs of the chain whose inputs did not get through. Computed only for the
 * graph of an item, never on the hot path. Every read pins the chain key. Holds no content.
 *
 * A verdict per version needs the times each artifact was written, which `span` holds only in the
 * `obs_*` columns of the index and source events: this read does not use them, so the chain is
 * never `current` or `stale`: it is `unknown` with the reason `unclear`, or `no_retrieval_time`.
 */
import { sql } from "drizzle-orm";
import { z } from "zod";
import {
  MAX_CHAIN_LISTED,
  type AtRead,
  type ChainFreshness,
  type ChainGap,
} from "#shared/provenance";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import {
  candidatesOf,
  inList,
  lineageStepOf,
  loadStepArtifacts,
  notThroughOf,
  stepRow,
  stepRowsOf,
  supersededSteps,
  type LineageStep,
  type StepArtifacts,
  type StepRow,
} from "./step-lineage";

/** What the verdict needs of the read and of the walk. */
export interface ChainInput {
  /** The steps the walk met, with what they name. */
  steps: readonly {
    row: StepRow;
    step: LineageStep;
    artifacts: StepArtifacts;
  }[];
  /** The read: ISO text for the response and exact text for SQL; null when no time is known. */
  readAt: { iso: string; exact: string } | null;
  /** The walk stopped at its depth or row limit. */
  walkCut: boolean;
}

/** Failed steps of the runs of the steps the walk met, with inputs that did not get through, oldest first. */
async function gapsOf(
  tx: TenantTx,
  chain: LedgerContext,
  input: ChainInput,
): Promise<ChainGap[]> {
  const runs = [
    ...new Set(
      input.steps.flatMap((s) =>
        s.row.pipeline_ref === null ? [] : [s.row.pipeline_ref],
      ),
    ),
  ];
  if (runs.length === 0) return [];
  const rows = z
    .array(stepRow)
    .parse(
      await tx.execute(stepRowsOf(chain, sql`pipeline_ref in ${inList(runs)}`)),
    );
  const steps = rows.filter((r) => r.is_step).map(lineageStepOf);
  const artifacts = await loadStepArtifacts(tx, chain, candidatesOf(steps));
  const superseded = supersededSteps(steps, artifacts);
  const missing = notThroughOf(steps, artifacts, superseded);
  const refOf = new Map(rows.map((r) => [r.id, r]));
  return steps
    .filter((s) => missing.has(s.rowId))
    .sort((a, b) => (a.startedAt ?? "").localeCompare(b.startedAt ?? "", "en"))
    .slice(0, MAX_CHAIN_LISTED)
    .map((s) => ({
      stepId: `step:${refOf.get(s.rowId)!.span_ref}`,
      name: s.stepName,
      notThrough: missing.get(s.rowId)!.length,
    }));
}

/** The verdict of the chain at the read (see the header for why it is never `current` or `stale`). */
export async function chainFreshness(
  tx: TenantTx,
  chain: LedgerContext,
  input: ChainInput,
): Promise<ChainFreshness> {
  const gaps = await gapsOf(tx, chain, input);
  return {
    state: "unknown",
    reason: input.readAt === null ? "no_retrieval_time" : "unclear",
    at: input.readAt?.iso ?? null,
    staleNodeIds: [],
    unjudged: 0,
    gaps,
  };
}

export type { AtRead };
