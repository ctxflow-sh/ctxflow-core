/**
 * Freshness of the chain of an item at the time it was read (7-4): one verdict per version the walk
 * met (`artifactStatesAt`, from the writes the spans declare) and one for the chain, plus the failed
 * steps of the runs of the chain whose inputs did not get through. Computed only for the graph of an
 * item, never on the hot path. Every read pins the chain key. Holds no content.
 */
import { sql } from "drizzle-orm";
import { z } from "zod";
import {
  MAX_CHAIN_LISTED,
  MAX_CHAIN_NODES,
  type AtRead,
  type ChainFreshness,
  type ChainGap,
  type ChainReason,
  type LinkReason,
} from "#shared/provenance";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { runOfSpans, tracesOfRunsSql } from "./run-traces";
import { artifactStatesAt, type StateNode } from "./artifact-state";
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
  /** The item matches several versions. */
  ambiguous: boolean;
  /** The version nodes the walk met, the start included, with their distance from the item. */
  nodes: readonly (StateNode & { depth: number })[];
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
  // A run is its traces (a worker's spans carry no mark); a step with no run joins the others of its trace.
  const traces = [...new Set(input.steps.map((s) => s.row.trace_id))];
  if (runs.length === 0 && traces.length === 0) return [];
  const scope = [
    ...(runs.length === 0
      ? []
      : [sql`trace_id in (${tracesOfRunsSql(chain, runs)})`]),
    ...(traces.length === 0 ? [] : [sql`trace_id in ${inList(traces)}`]),
  ];
  const either = sql.join(scope, sql` or `);
  const scopeSql = sql`((${either}) and (step_name is not null or step_kind is not null))`;
  const rows = z
    .array(stepRow)
    .parse(await tx.execute(stepRowsOf(chain, scopeSql)));
  // A worker's span carries no mark: its run is the one its trace gives it, so a later attempt can take it over.
  const unmarked = rows.filter((r) => r.pipeline_ref === null);
  const ofRun = await runOfSpans(tx, chain, [
    ...new Set(unmarked.map((r) => r.trace_id)),
  ]);
  const steps = rows
    .filter((r) => r.is_step || r.step_kind !== null)
    .map((r) =>
      lineageStepOf({
        ...r,
        pipeline_ref:
          r.pipeline_ref ?? ofRun.get(r.trace_id)?.(r.span_id) ?? null,
      }),
    );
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

/** The reasons that stop a chain from being `current` without being `stale`. */
const UNCLEAR: readonly LinkReason[] = [
  "not_written_before_read",
  "unclear_later_write",
];

/**
 * The verdict of the chain and of each node at the read, by node key. Order of the rules: an
 * ambiguous item; no time of the read; a `stale` node (the closest to the item gives the reason); a
 * walk cut or more than `MAX_CHAIN_NODES` nodes; a node that cannot be ordered; no node with a
 * version; otherwise `current`. A node with no version does not block `current`: it only counts in
 * `unjudged`.
 */
export async function chainFreshness(
  tx: TenantTx,
  chain: LedgerContext,
  input: ChainInput,
): Promise<{ freshness: ChainFreshness; atRead: Map<string, AtRead> }> {
  const at = input.readAt?.iso ?? null;
  const base = { at, staleNodeIds: [], unjudged: 0, gaps: [] };
  const verdict = (state: ChainFreshness["state"], reason: ChainReason) => ({
    freshness: { ...base, state, reason },
    atRead: new Map<string, AtRead>(),
  });
  if (input.ambiguous) return verdict("unknown", "ambiguous_item");
  const gaps = await gapsOf(tx, chain, input);
  if (input.readAt === null) {
    const none = verdict("unknown", "no_retrieval_time");
    return { ...none, freshness: { ...none.freshness, gaps } };
  }
  const closest = [...input.nodes].sort(
    (a, b) => a.depth - b.depth || a.key.localeCompare(b.key, "en"),
  );
  const judged = closest.slice(0, MAX_CHAIN_NODES);
  const atRead = await artifactStatesAt(tx, chain, judged, input.readAt.exact);
  const verdicts = judged.flatMap((n) => {
    const v = atRead.get(n.key);
    return v === undefined ? [] : [{ key: n.key, ...v }];
  });
  const stale = verdicts.filter((v) => v.state === "stale");
  const unjudged = verdicts.filter((v) => v.reason === "no_version").length;
  let state: ChainFreshness["state"] = "current";
  let reason: ChainReason = "judged_current";
  const first = stale[0];
  if (first !== undefined) {
    state = "stale";
    reason = first.reason === "deleted" ? "deleted" : "newer_version";
  } else if (input.walkCut || input.nodes.length > MAX_CHAIN_NODES) {
    state = "unknown";
    reason = "chain_cut";
  } else if (verdicts.some((v) => UNCLEAR.includes(v.reason))) {
    state = "unknown";
    reason = "unclear";
  } else if (unjudged === verdicts.length) {
    state = "unknown";
    reason = "no_versions";
  }
  return {
    freshness: {
      at,
      state,
      reason,
      staleNodeIds: stale.slice(0, MAX_CHAIN_LISTED).map((v) => v.key),
      unjudged,
      gaps,
    },
    atRead,
  };
}

export type { AtRead };
