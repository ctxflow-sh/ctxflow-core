/**
 * Freshness of the chain of an item at the time it was read (7-4): one verdict per version the walk met
 * (`artifact_state_at`) and one for the chain, plus the failed steps of the runs of the chain whose inputs
 * did not get through (`step_omission`). Computed only for the graph of an item, never on the hot path
 * (C6, metrics, Health keep their own rule). Every read pins the chain key. Holds no content.
 */
import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import {
  CHAIN_STATES,
  LINK_REASONS,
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
import { inList } from "./display-facts";
import { chainSql, ISO } from "./pipelines";

/** A version node of the walk: its id in the response, the artifact and the version (null: unknown). */
export interface ChainNode {
  key: string;
  artifactId: number;
  versionId: number | null;
  depth: number;
}

/** What the verdict needs of the read and of the walk. */
export interface ChainInput {
  /** Nodes of artifact the walk met, before grouping, the start included. */
  nodes: readonly ChainNode[];
  /** Ids of the steps the walk met. */
  stepIds: readonly number[];
  /** The read: ISO text for the response and exact text for SQL; null when no time is known. */
  readAt: { iso: string; exact: string } | null;
  /** The walk stopped at its depth or row limit. */
  walkCut: boolean;
  /** The item matches several artifacts. */
  ambiguous: boolean;
}

const stateRows = z.array(
  z.object({
    artifact_id: z.coerce.number(),
    artifact_version_id: z.coerce.number().nullable(),
    state: z.enum(CHAIN_STATES),
    reason: z.enum(LINK_REASONS),
    newer_version_label: z.string().nullable(),
    newer_at: z.string().nullable(),
    newer_step_id: z.coerce.number().nullable(),
  }),
);

const arraySql = (values: readonly (number | null)[]): SQL =>
  sql`array[${sql.join(
    values.map((v) => (v === null ? sql`null::bigint` : sql`${v}::bigint`)),
    sql`, `,
  )}]::bigint[]`;

/** Verdicts of the nodes at `read`, by node id; closest nodes first when there are more than the cap. */
async function judge(
  tx: TenantTx,
  chain: LedgerContext,
  nodes: readonly ChainNode[],
  exact: string,
): Promise<Map<string, AtRead>> {
  const out = new Map<string, AtRead>();
  const byIds = new Map(
    nodes.map((n) => [`${n.artifactId}:${n.versionId ?? 0}`, n.key]),
  );
  const rows = stateRows.parse(
    await tx.execute(sql`
      select r.artifact_id, r.artifact_version_id, r.state, r.reason, nv.version_label as newer_version_label,
             ${ISO("r.newer_at")} as newer_at, r.newer_step_id
      from artifact_state_at(${chain.tenantId}, ${chain.projectId}, ${chain.environmentId},
        ${arraySql(nodes.map((n) => n.artifactId))}, ${arraySql(nodes.map((n) => n.versionId))},
        ${exact}::timestamptz) r
      left join artifact_version nv on ${chainSql("nv", chain)} and nv.id = r.newer_version_id`),
  );
  for (const r of rows) {
    const key = byIds.get(`${r.artifact_id}:${r.artifact_version_id ?? 0}`);
    if (key === undefined) continue;
    out.set(key, {
      state: r.state,
      reason: r.reason,
      newerVersionLabel: r.newer_version_label,
      newerAt: r.newer_at,
      newerStepId: r.newer_step_id === null ? null : `step:${r.newer_step_id}`,
    });
  }
  return out;
}

const gapRows = z.array(
  z.object({ step_id: z.coerce.number(), name: z.string(), n: z.number() }),
);

/** Failed steps of the runs of the steps the walk met, with inputs that did not get through, oldest first. */
async function gapsOf(
  tx: TenantTx,
  chain: LedgerContext,
  stepIds: readonly number[],
): Promise<ChainGap[]> {
  if (stepIds.length === 0) return [];
  const rows = gapRows.parse(
    await tx.execute(sql`
      with walked as (
        select s.pipeline_id, s.trace_ref from step s
        where ${chainSql("s", chain)} and s.id in ${inList(stepIds)}
      )
      select o.step_id, s.name,
             count(distinct o.input_artifact_id::text || ':' || coalesce(o.input_version_id::text, ''))::int as n
      from step_omission o
      join step s on ${chainSql("s", chain)} and s.id = o.step_id
      where ${chainSql("o", chain)}
        and (o.pipeline_id in (select w.pipeline_id from walked w where w.pipeline_id is not null)
             or (o.pipeline_id is null and o.trace_ref in (select w.trace_ref from walked w where w.pipeline_id is null)))
      group by o.step_id, s.name, s.started_at
      order by s.started_at, o.step_id
      limit ${MAX_CHAIN_LISTED}`),
  );
  return rows.map((r) => ({
    stepId: `step:${r.step_id}`,
    name: r.name,
    notThrough: r.n,
  }));
}

/** The reasons that stop a chain from being `current` without being `stale`. */
const UNCLEAR: readonly LinkReason[] = [
  "not_written_before_read",
  "unclear_later_write",
];

/**
 * The verdict of the chain and of each node at the read, by node id. Order of the rules: no time of the
 * read; a `stale` node (the closest to the item gives the reason); a walk cut or more than
 * `MAX_CHAIN_NODES` nodes; a node that cannot be ordered; no node with a version; otherwise `current`.
 * A node with no version does not block `current`: it only counts in `unjudged`.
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
  const gaps = await gapsOf(tx, chain, input.stepIds);
  if (input.readAt === null) {
    const none = verdict("unknown", "no_retrieval_time");
    return { ...none, freshness: { ...none.freshness, gaps } };
  }
  const closest = [...input.nodes].sort(
    (a, b) => a.depth - b.depth || a.key.localeCompare(b.key, "en"),
  );
  const judged = closest.slice(0, MAX_CHAIN_NODES);
  const atRead = await judge(tx, chain, judged, input.readAt.exact);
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
