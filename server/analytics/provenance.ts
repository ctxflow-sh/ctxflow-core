/**
 * The provenance graph of an item, an artifact or a pipeline run (7-3): `provenance_walk` over the edges
 * of the data side, then what the response needs on top: node facts, the consumption by turns, groups of
 * siblings, the depth and node limits. Every read pins the chain key. Holds no content: ids, versions,
 * declared names, counts and states.
 */
import { and, eq, sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import {
  MAX_EXPANDED_GROUP,
  MAX_PROVENANCE_NODES,
  PROVENANCE_GROUP_THRESHOLD,
  type ArtifactFacts,
  type ArtifactNode,
  type ConsumptionMatch,
  type GroupNode,
  type ProvenanceEdge,
  type ProvenanceGraph,
  type ProvenanceNode,
  type ProvenanceQuery,
  type StepNode,
  type TurnNode,
  type VersionState,
} from "#shared/provenance";
import { contextItem, toolCall } from "../db/schema";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { chainFreshness } from "./chain-freshness";
import { chunkKey, chunkOrdinals, inList, sourceTitles } from "./display-facts";
import { withoutJit } from "./lineage";
import {
  arraySql,
  chainSql,
  declaredText,
  ISO,
  isInstrumented,
  stepRowShape,
} from "./pipelines";
import { turnIdByRef } from "./refs";

/** Rows the walk may return (the extra one only tells the cut). */
const MAX_HOPS = 2000;
/** Items of consumption read for the artifacts reached. */
const MAX_CONSUMERS = 50;
/** Start nodes a run gives at most. */
const MAX_RUN_STARTS = 100;

const id = z.coerce.number();
const nullableId = z.coerce.number().nullable();
const matchField = z.enum(["kind", "plain", "ambiguous"]).nullable();

const walkRows = z.array(
  z.object({
    depth: z.number(),
    edge_id: id,
    kind: z.enum(["input", "output", "unobserved"]),
    step_id: nullableId,
    trace_ref: z.string(),
    link_confidence: z.enum(["declared", "matched", "unobserved"]),
    from_artifact_id: nullableId,
    from_version_id: nullableId,
    from_match: matchField,
    to_artifact_id: nullableId,
    to_version_id: nullableId,
    to_match: matchField,
  }),
);
type WalkRow = z.infer<typeof walkRows>[number];

/** A version node: an artifact and one of its versions (null: unknown version, it matches every version). */
interface Start {
  artifactId: number;
  versionId: number | null;
}

const nodeKey = (artifactId: number, versionId: number | null): string =>
  `artifact:${artifactId}:${versionId ?? 0}`;

const notFound = (what: string) =>
  createError({ statusCode: 404, statusMessage: `${what} not found` });

const matchRows = z.array(
  z.object({
    artifact_id: id,
    artifact_version_id: nullableId,
    match: z.enum(["version", "live", "ambiguous", "artifact"]),
  }),
);

/** The start of an `item` query: the artifacts the item stands for (contract C-1 of 7-1) and the turn that read it. */
async function itemStart(
  tx: TenantTx,
  chain: LedgerContext,
  query: Extract<ProvenanceQuery, { start: "item" }>,
): Promise<{
  starts: (Start & { match: ConsumptionMatch })[];
  turnId: number;
  /** When the item was read: ISO for the response and exact text for SQL; null when no time is known. */
  readAt: { iso: string; exact: string } | null;
}> {
  const turnId = await turnIdByRef(tx, chain, query.turn);
  if (turnId === null) throw notFound("Turn");
  const [call] = await tx
    .select({ id: toolCall.id })
    .from(toolCall)
    .where(
      and(
        eq(toolCall.tenantId, chain.tenantId),
        eq(toolCall.projectId, chain.projectId),
        eq(toolCall.environmentId, chain.environmentId),
        eq(toolCall.turnId, turnId),
        eq(toolCall.spanRef, query.call),
      ),
    );
  if (call === undefined) throw notFound("Tool call");
  const [item] = await tx
    .select({ id: contextItem.id })
    .from(contextItem)
    .where(
      and(
        eq(contextItem.tenantId, chain.tenantId),
        eq(contextItem.projectId, chain.projectId),
        eq(contextItem.environmentId, chain.environmentId),
        eq(contextItem.toolCallId, call.id),
        eq(contextItem.rank, query.rank),
      ),
    );
  if (item === undefined) throw notFound("Item");
  const rows = matchRows.parse(
    await tx.execute(
      sql`select artifact_id, artifact_version_id, match
          from artifact_of_item(${chain.tenantId}, ${chain.projectId}, ${chain.environmentId}, ${item.id})`,
    ),
  );
  const read = z
    .array(
      z.object({ iso: z.string().nullable(), exact: z.string().nullable() }),
    )
    .parse(
      await tx.execute(sql`
        select ${ISO("coalesce(tc.started_at, t.started_at)")} as iso,
               coalesce(tc.started_at, t.started_at)::text as exact
        from tool_call tc
        left join turn t on t.tenant_id = tc.tenant_id and t.project_id = tc.project_id
                        and t.environment_id = tc.environment_id and t.id = tc.turn_id
        where ${chainSql("tc", chain)} and tc.id = ${call.id}`),
    )[0];
  return {
    turnId,
    readAt:
      read?.iso == null || read.exact === null
        ? null
        : { iso: read.iso, exact: read.exact },
    starts: rows.map((r) => ({
      artifactId: r.artifact_id,
      versionId: r.artifact_version_id,
      match: r.match,
    })),
  };
}

/** The start of an `artifact` query. A version key that names no version of the artifact is a 404. */
async function artifactStart(
  tx: TenantTx,
  chain: LedgerContext,
  query: Extract<ProvenanceQuery, { start: "artifact" }>,
): Promise<Start> {
  const rows = z.array(z.object({ id, version_id: nullableId })).parse(
    await tx.execute(sql`
        select a.id, v.id as version_id
        from artifact a
        left join artifact_version v on v.tenant_id = a.tenant_id and v.project_id = a.project_id
                                    and v.environment_id = a.environment_id and v.artifact_id = a.id
                                    and v.version_key = ${query.version ?? ""}
        where ${chainSql("a", chain)} and a.kind = ${query.kind} and a.artifact_ref = ${query.ref}`),
  );
  const row = rows[0];
  if (row === undefined) throw notFound("Artifact");
  if (query.version !== undefined && row.version_id === null) {
    throw notFound("Version");
  }
  return { artifactId: row.id, versionId: row.version_id };
}

/** SQL of the steps of a run: a declared run by its pipeline ref, a run of a trace by the trace and no pipeline. */
const stepsOfRun = (chain: LedgerContext, runRef: string, kind: string): SQL =>
  kind === "declared"
    ? sql`select s.id from step s join pipeline p on p.tenant_id = s.tenant_id and p.project_id = s.project_id
          and p.environment_id = s.environment_id and p.id = s.pipeline_id
          where ${chainSql("s", chain)} and p.ref = ${runRef}`
    : sql`select s.id from step s where ${chainSql("s", chain)} and s.pipeline_id is null and s.trace_ref = ${runRef}`;

/**
 * The start of a `run` query. Forward: the artifacts the run takes from outside and the ones its entry
 * steps (no inputs) produce; backward: the artifacts it leaves unused and the inputs of its exit steps
 * (no outputs). With none of those (a closed cycle), every artifact of the run.
 */
async function runStart(
  tx: TenantTx,
  chain: LedgerContext,
  runRef: string,
  direction: "backward" | "forward",
): Promise<{ starts: Start[]; cut: number }> {
  const runs = z
    .array(z.object({ kind: z.enum(["declared", "trace"]) }))
    .parse(
      await tx.execute(
        sql`select kind from pipeline_run_list r where ${chainSql("r", chain)} and r.run_ref = ${runRef}`,
      ),
    );
  const run = runs[0];
  if (run === undefined) throw notFound("Run");
  const picked =
    direction === "forward"
      ? sql`select i.art, i.ver from ins i
            where not exists (select 1 from outs o where o.art = i.art and (i.ver is null or o.ver is null or o.ver = i.ver))
            union
            select o.art, o.ver from outs o where not exists (select 1 from ins i where i.step_id = o.step_id)`
      : sql`select o.art, o.ver from outs o
            where not exists (select 1 from ins i where i.art = o.art and (i.ver is null or o.ver is null or o.ver = i.ver))
            union
            select i.art, i.ver from ins i where not exists (select 1 from outs o where o.step_id = i.step_id)`;
  const rows = z.array(z.object({ art: id, ver: nullableId, total: id })).parse(
    await tx.execute(sql`
        with s as (${stepsOfRun(chain, runRef, run.kind)}), e as (
          select r.step_id, r.input_artifact_id as ia, r.input_version_id as iv,
                 r.output_artifact_id as oa, r.output_version_id as ov
          from artifact_edge_open r
          where ${chainSql("r", chain)} and r.step_id in (select id from s)
            and (r.input_artifact_id is null or r.output_artifact_id is null)
            and coalesce(r.input_match, r.output_match) is distinct from 'none'
        ), ins as (select step_id, ia as art, iv as ver from e where ia is not null),
        outs as (select step_id, oa as art, ov as ver from e where oa is not null),
        picked as (${picked}),
        every as (select art, ver from ins union select art, ver from outs)
        select art, ver, count(*) over () as total
        from (select * from picked union all select * from every where not exists (select 1 from picked)) x
        order by art, ver nulls first
        limit ${MAX_RUN_STARTS}`),
  );
  return {
    starts: rows.map((r) => ({ artifactId: r.art, versionId: r.ver })),
    cut: Math.max(0, (rows[0]?.total ?? 0) - rows.length),
  };
}

async function walk(
  tx: TenantTx,
  chain: LedgerContext,
  direction: "backward" | "forward",
  starts: readonly Start[],
  depth: number,
): Promise<WalkRow[]> {
  return walkRows.parse(
    await tx.execute(sql`
      select * from provenance_walk(${chain.tenantId}, ${chain.projectId}, ${chain.environmentId}, ${direction},
        ${arraySql(starts.map((s) => s.artifactId))}, ${arraySql(starts.map((s) => s.versionId))},
        ${depth}::int, ${MAX_HOPS}::int)`),
  );
}

/** A version node of the walk before its facts are read. */
interface VersionNode {
  artifactId: number;
  versionId: number | null;
  depth: number;
  start: boolean;
  match: "kind" | "plain" | "ambiguous" | null;
}

/** True when `s` names the node `n`: the same artifact and a version both name, or one that is unknown. */
const startsNode = (s: Start, n: VersionNode): boolean =>
  n.artifactId === s.artifactId &&
  (s.versionId === null || n.versionId === null || n.versionId === s.versionId);

/** Marks the start nodes; a start the walk never reached (no edges) is a node of its own. */
function markStarts(
  versions: Map<string, VersionNode>,
  starts: readonly Start[],
): void {
  for (const s of starts) {
    const same = [...versions.values()].filter((n) => startsNode(s, n));
    for (const n of same) n.start = true;
    if (same.length === 0) {
      versions.set(nodeKey(s.artifactId, s.versionId), {
        artifactId: s.artifactId,
        versionId: s.versionId,
        depth: 0,
        start: true,
        match: null,
      });
    }
  }
}

/** Artifacts the rows reach with an unknown version (null): each one is a single node. */
function openArtifacts(rows: readonly WalkRow[]): Set<number> {
  const open = new Set<number>();
  for (const r of rows) {
    if (r.from_artifact_id !== null && r.from_version_id === null)
      open.add(r.from_artifact_id);
    if (r.to_artifact_id !== null && r.to_version_id === null)
      open.add(r.to_artifact_id);
  }
  return open;
}

/** The nodes and edges the walk rows describe, with the depth of each node (steps from the start). */
function graphOfRows(
  rows: readonly WalkRow[],
  direction: "backward" | "forward",
  starts: readonly Start[],
): {
  versions: Map<string, VersionNode>;
  steps: Map<number, number>;
  edges: ProvenanceEdge[];
} {
  // The end of a row that the walk reached last is `to` going forward and `from` going backward: one
  // more step from the start than the end it came from.
  const farEnd = direction === "forward" ? "to" : "from";
  const versions = new Map<string, VersionNode>();
  const steps = new Map<number, number>();
  const edges: ProvenanceEdge[] = [];
  // An artifact the walk reached with an unknown version (null) is one node: the unknown version
  // stands for every version of it, so the versions seen with it join it and the chain is not cut.
  const open = openArtifacts(rows);
  const touch = (r: WalkRow, end: "from" | "to"): string => {
    const artifactId = end === "from" ? r.from_artifact_id : r.to_artifact_id;
    if (artifactId === null) throw new Error("walk row without an artifact");
    const rowVersion = end === "from" ? r.from_version_id : r.to_version_id;
    const versionId = open.has(artifactId) ? null : rowVersion;
    const match = end === "from" ? r.from_match : r.to_match;
    const depth = end === farEnd ? r.depth : r.depth - 1;
    const key = nodeKey(artifactId, versionId);
    const known = versions.get(key);
    if (known === undefined) {
      versions.set(key, { artifactId, versionId, depth, start: false, match });
    } else {
      known.depth = Math.min(known.depth, depth);
      known.match = known.match ?? match;
    }
    return key;
  };
  const stepNode = (r: WalkRow): string => {
    if (r.step_id === null) throw new Error("walk row without a step");
    steps.set(r.step_id, Math.min(steps.get(r.step_id) ?? r.depth, r.depth));
    return `step:${r.step_id}`;
  };
  for (const r of rows) {
    // An input row goes from its version to the step, an output row from the step to its version.
    const from = r.kind === "output" ? stepNode(r) : touch(r, "from");
    const to = r.kind === "input" ? stepNode(r) : touch(r, "to");
    edges.push(edge(`${r.kind[0]}:${r.edge_id}`, from, to, r.link_confidence));
  }
  markStarts(versions, starts);
  return { versions, steps, edges };
}

function edge(
  id: string,
  from: string,
  to: string,
  confidence: ProvenanceEdge["confidence"],
): ProvenanceEdge {
  return {
    id,
    from,
    to,
    kind: "derivation",
    confidence,
    ended: null,
    match: null,
  };
}

const artifactRows = z.array(
  z.object({
    id,
    kind: z.string(),
    artifact_ref: z.string(),
    namespaces: z.array(z.string()),
  }),
);
const versionRows = z.array(
  z.object({
    id,
    artifact_id: id,
    version_key: z.string(),
    version_label: z.string().nullable(),
  }),
);
const liveRows = z.array(
  z.object({
    artifact_id: id,
    artifact_version_id: id,
    first_seen: z.string(),
    live: z.boolean(),
    live_since: z.string().nullable(),
  }),
);

/** The versions of each artifact and where they stand now: first seen, live or not. */
interface VersionBook {
  artifacts: Map<number, z.infer<typeof artifactRows>[number]>;
  versions: Map<number, z.infer<typeof versionRows>[number]>;
  /** By artifact: the versions seen in a write, by first time then key, for the ordinals. */
  seen: Map<number, { versionId: number; firstSeen: string }[]>;
  live: Map<number, z.infer<typeof liveRows>>;
}

async function readVersionBook(
  tx: TenantTx,
  chain: LedgerContext,
  artifactIds: readonly number[],
): Promise<VersionBook> {
  const book: VersionBook = {
    artifacts: new Map(),
    versions: new Map(),
    seen: new Map(),
    live: new Map(),
  };
  if (artifactIds.length === 0) return book;
  const list = inList(artifactIds);
  const artifacts = artifactRows.parse(
    await tx.execute(sql`
      select a.id, a.kind, a.artifact_ref, a.namespaces from artifact a
      where ${chainSql("a", chain)} and a.id in ${list}`),
  );
  for (const a of artifacts) book.artifacts.set(a.id, a);
  if (artifacts.length === 0) return book;
  const identities = sql.join(
    artifacts.map(
      (a) => sql`(l.kind = ${a.kind} and l.artifact_ref = ${a.artifact_ref})`,
    ),
    sql` or `,
  );
  const [versions, live] = await Promise.all([
    tx.execute(sql`
      select v.id, v.artifact_id, v.version_key, v.version_label from artifact_version v
      where ${chainSql("v", chain)} and v.artifact_id in ${list}`),
    // Kind and ref are the partition of the view: filtering on them reads these artifacts only.
    tx.execute(sql`
      select l.artifact_id, l.artifact_version_id, min(l.valid_from)::text as first_seen,
             bool_or(l.valid_to is null) as live,
             (max(l.valid_from) filter (where l.valid_to is null))::text as live_since
      from artifact_version_live l
      where ${chainSql("l", chain)} and (${identities}) and l.artifact_id in ${list}
      group by 1, 2`),
  ]);
  for (const v of versionRows.parse(versions)) book.versions.set(v.id, v);
  for (const l of liveRows.parse(live)) {
    book.live.set(l.artifact_id, [...(book.live.get(l.artifact_id) ?? []), l]);
    book.seen.set(l.artifact_id, [
      ...(book.seen.get(l.artifact_id) ?? []),
      { versionId: l.artifact_version_id, firstSeen: l.first_seen },
    ]);
  }
  return book;
}

/** State of a version now (see `VersionState`) and the label of the version that replaced it. */
function stateOf(
  book: VersionBook,
  artifactId: number,
  versionId: number | null,
): { state: VersionState; nowLabel: string | null } {
  const rows = book.live.get(artifactId) ?? [];
  if (versionId === null || rows.length === 0) {
    return { state: "unknown", nowLabel: null };
  }
  if (rows.some((r) => r.artifact_version_id === versionId && r.live)) {
    return { state: "current", nowLabel: null };
  }
  const now = rows
    .filter((r) => r.live)
    .sort((a, b) => (b.live_since ?? "").localeCompare(a.live_since ?? ""))[0];
  if (now === undefined) return { state: "deleted", nowLabel: null };
  return {
    state: "replaced",
    nowLabel: book.versions.get(now.artifact_version_id)?.version_label ?? null,
  };
}

/** 1-based place of a version among the ones seen in a write, by first time then key (never by id). */
function ordinalOf(
  book: VersionBook,
  artifactId: number,
  versionId: number,
): { ordinal: number | null; firstSeen: string | null } {
  const seen = book.seen.get(artifactId) ?? [];
  const ordered = [...seen].sort(
    (a, b) =>
      new Date(a.firstSeen).getTime() - new Date(b.firstSeen).getTime() ||
      (book.versions.get(a.versionId)?.version_key ?? "").localeCompare(
        book.versions.get(b.versionId)?.version_key ?? "",
        "en",
        { sensitivity: "variant" },
      ),
  );
  const at = ordered.findIndex((s) => s.versionId === versionId);
  const found = ordered[at];
  return {
    ordinal: at < 0 ? null : at + 1,
    firstSeen:
      found === undefined ? null : new Date(found.firstSeen).toISOString(),
  };
}

/** What a visible name is made of, for the artifacts of the response: documents, chunks and records. */
async function readFacts(
  tx: TenantTx,
  chain: LedgerContext,
  artifacts: readonly { kind: string; ref: string }[],
): Promise<Map<string, ArtifactFacts>> {
  const facts = new Map<string, ArtifactFacts>();
  const key = (kind: string, ref: string) => `${kind}\0${ref}`;
  const chunks = artifacts.filter((a) => a.kind === "chunk").map((a) => a.ref);
  const records = artifacts
    .filter((a) => a.kind === "record")
    .map((a) => a.ref);
  const documents = artifacts
    .filter((a) => a.kind === "document")
    .map((a) => a.ref);
  const [chunkSources, dataSources] = await Promise.all([
    chunks.length === 0
      ? []
      : tx.execute(sql`
          select distinct on (e.chunk_id) e.chunk_id, e.source_id
          from index_event e
          where ${chainSql("e", chain)} and e.chunk_id in ${inList(chunks)} and e.origin = 'pipeline'
            and e.source_id is not null
          order by e.chunk_id, e.observed_at desc, e.id desc`),
    records.length === 0
      ? []
      : tx.execute(sql`
          select distinct on (i.item_ref) i.item_ref, i.declared_c1 ->> 'ctxflow.data.source' as data_source
          from context_item i
          where ${chainSql("i", chain)} and i.identified and i.kind = 'record'
            and i.item_ref in ${inList(records)}
            and nullif(i.declared_c1 ->> 'ctxflow.data.source', '') is not null
          order by i.item_ref, i.id desc`),
  ]);
  const sourceOfChunk = new Map(
    z
      .array(z.object({ chunk_id: z.string(), source_id: z.string() }))
      .parse(chunkSources)
      .map((r) => [r.chunk_id, r.source_id] as const),
  );
  const dataSourceOf = new Map(
    z
      .array(z.object({ item_ref: z.string(), data_source: z.string() }))
      .parse(dataSources)
      .map((r) => [r.item_ref, r.data_source] as const),
  );
  const sourceIds = [...documents, ...records, ...sourceOfChunk.values()];
  const [titles, ordinals] = await Promise.all([
    sourceTitles(tx, chain, sourceIds),
    chunkOrdinals(
      tx,
      chain,
      chunks.map((ref) => ({
        sourceId: sourceOfChunk.get(ref) ?? null,
        itemRef: ref,
      })),
    ),
  ]);
  for (const ref of documents) {
    facts.set(key("document", ref), {
      sourceTitle: titles.get(ref) ?? null,
      sourceId: ref,
      chunkOrdinal: null,
      dataSource: null,
    });
  }
  for (const ref of records) {
    facts.set(key("record", ref), {
      sourceTitle: titles.get(ref) ?? null,
      sourceId: ref,
      chunkOrdinal: null,
      dataSource: dataSourceOf.get(ref) ?? null,
    });
  }
  for (const ref of chunks) {
    const sourceId = sourceOfChunk.get(ref) ?? null;
    facts.set(key("chunk", ref), {
      sourceTitle: sourceId === null ? null : (titles.get(sourceId) ?? null),
      sourceId,
      chunkOrdinal: ordinals.get(chunkKey(sourceId, ref)) ?? null,
      dataSource: null,
    });
  }
  return facts;
}

const stepNodeRows = z.array(
  stepRowShape.extend({ run_ref: z.string().nullable() }),
);

async function readStepNodes(
  tx: TenantTx,
  chain: LedgerContext,
  depths: ReadonlyMap<number, number>,
): Promise<StepNode[]> {
  if (depths.size === 0) return [];
  const rows = stepNodeRows.parse(
    await tx.execute(sql`
      select s.id, s.trace_ref, s.span_ref, s.name, s.status, s.attempt, ${ISO("s.started_at")} as started_at,
             ${ISO("s.ended_at")} as ended_at, s.service_name, s.declared,
             (sup.step_id is not null) as superseded,
             case when p.id is not null then p.ref
                  when not exists (select 1 from step x where ${chainSql("x", chain)}
                                     and x.trace_ref = s.trace_ref and x.pipeline_id is not null)
                    then s.trace_ref end as run_ref
      from step s
      left join pipeline p on p.tenant_id = s.tenant_id and p.project_id = s.project_id
                          and p.environment_id = s.environment_id and p.id = s.pipeline_id
      left join step_superseded sup on sup.tenant_id = s.tenant_id and sup.project_id = s.project_id
                                   and sup.environment_id = s.environment_id and sup.step_id = s.id
      where ${chainSql("s", chain)} and s.id in ${inList([...depths.keys()])}`),
  );
  return rows.map((s) => ({
    id: `step:${s.id}`,
    type: "step",
    name: s.name,
    status: s.status,
    superseded: s.superseded,
    attempt: s.attempt,
    startedAt: s.started_at,
    endedAt: s.ended_at,
    serviceName: s.service_name,
    runRef: s.run_ref,
    traceId: s.trace_ref,
    spanId: s.span_ref,
    declared: declaredText(s.declared),
    depth: depths.get(s.id) ?? 0,
  }));
}

/** Why nothing came out of an input of a step, for the `input -> step` edges of a forward walk. */
async function readEnded(
  tx: TenantTx,
  chain: LedgerContext,
  edgeIds: readonly number[],
): Promise<Map<number, NonNullable<ProvenanceEdge["ended"]>>> {
  const ended = new Map<number, NonNullable<ProvenanceEdge["ended"]>>();
  if (edgeIds.length === 0) return ended;
  const rows = z
    .array(
      z.object({
        edge_id: id,
        ended: z.enum(["failed", "discarded", "no_output"]).nullable(),
      }),
    )
    .parse(
      await tx.execute(sql`
        select ei.id as edge_id,
          case
            when exists (select 1 from artifact_edge o
                         where ${chainSql("o", chain)} and o.step_id = ei.step_id
                           and o.input_version_id is null and o.output_version_id is not null
                           and (exists (select 1 from artifact_edge p where ${chainSql("p", chain)}
                                          and p.step_id = ei.step_id and p.input_version_id = ei.input_version_id
                                          and p.output_version_id = o.output_version_id)
                                or not exists (select 1 from artifact_edge p2 where ${chainSql("p2", chain)}
                                                 and p2.step_id = ei.step_id
                                                 and p2.output_version_id = o.output_version_id
                                                 and p2.input_version_id is not null))) then null
            when st.status = 'failed' then 'failed'
            when exists (select 1 from artifact_edge p3 where ${chainSql("p3", chain)} and p3.step_id = ei.step_id
                           and p3.input_version_id is not null and p3.output_version_id is not null) then 'discarded'
            else 'no_output' end as ended
        from artifact_edge ei
        join step st on st.tenant_id = ei.tenant_id and st.project_id = ei.project_id
                    and st.environment_id = ei.environment_id and st.id = ei.step_id
        where ${chainSql("ei", chain)} and ei.id in ${inList(edgeIds)}`),
    );
  for (const r of rows) if (r.ended !== null) ended.set(r.edge_id, r.ended);
  return ended;
}

const consumerRows = z.array(
  z.object({
    turn_id: id,
    artifact_id: id,
    artifact_version_id: nullableId,
    match: z.enum(["version", "live", "ambiguous", "artifact"]),
  }),
);

/** A turn that read an artifact of the graph, and how its item resolved to the artifact. */
interface Consumption {
  nodeKey: string;
  turnId: number;
  match: ConsumptionMatch;
}

async function readConsumers(
  tx: TenantTx,
  chain: LedgerContext,
  versions: ReadonlyMap<string, VersionNode>,
  kinds: ReadonlyMap<number, string>,
): Promise<Consumption[]> {
  const artifactIds = [
    ...new Set(
      [...versions.values()]
        .filter((n) =>
          ["chunk", "record"].includes(kinds.get(n.artifactId) ?? ""),
        )
        .map((n) => n.artifactId),
    ),
  ];
  if (artifactIds.length === 0) return [];
  const rows = consumerRows.parse(
    await tx.execute(sql`
      select turn_id, artifact_id, artifact_version_id, match
      from artifact_consumers(${chain.tenantId}, ${chain.projectId}, ${chain.environmentId},
        ${arraySql(artifactIds)}, ${MAX_CONSUMERS}::int)`),
  );
  const out: Consumption[] = [];
  for (const r of rows) {
    // A read of one version hangs on that version's node (or on the node of unknown version of the
    // artifact), never on another version; a read with no version hangs on the nearest node.
    const nodes = [...versions.entries()]
      .filter(([, n]) => n.artifactId === r.artifact_id)
      .filter(
        ([, n]) =>
          r.artifact_version_id === null ||
          n.versionId === null ||
          n.versionId === r.artifact_version_id,
      )
      .sort((a, b) => a[1].depth - b[1].depth);
    const key = nodes[0]?.[0];
    if (key !== undefined)
      out.push({ nodeKey: key, turnId: r.turn_id, match: r.match });
  }
  return out;
}

const turnRows = z.array(
  z.object({
    id,
    ref: z.string(),
    seq: z.number().nullable(),
    started_at: z.string().nullable(),
    conversation_ref: z.string().nullable(),
    conversation_title: z.string().nullable(),
    conversation_started_at: z.string().nullable(),
  }),
);

async function readTurnNodes(
  tx: TenantTx,
  chain: LedgerContext,
  turnIds: readonly number[],
): Promise<Map<number, Omit<TurnNode, "depth">>> {
  const out = new Map<number, Omit<TurnNode, "depth">>();
  if (turnIds.length === 0) return out;
  const rows = turnRows.parse(
    await tx.execute(sql`
      select t.id, t.ref, t.seq, ${ISO("t.started_at")} as started_at,
             c.ref as conversation_ref, c.title as conversation_title,
             ${ISO("c.first_seen")} as conversation_started_at
      from turn t
      left join conversation c on c.tenant_id = t.tenant_id and c.project_id = t.project_id
                              and c.environment_id = t.environment_id and c.id = t.conversation_id
      where ${chainSql("t", chain)} and t.id in ${inList(turnIds)}`),
  );
  for (const r of rows) {
    out.set(r.id, {
      id: `turn:${r.ref}`,
      type: "turn",
      turnRef: r.ref,
      seq: r.seq,
      conversationRef: r.conversation_ref,
      conversationTitle: r.conversation_title,
      conversationStartedAt: r.conversation_started_at,
      startedAt: r.started_at,
    });
  }
  return out;
}

const plainRows = z.array(
  z.object({ plain_version_id: id, candidates: z.number() }),
);

/** Candidates of the plain values that match several declared artifacts, by plain version. */
async function readCandidates(
  tx: TenantTx,
  chain: LedgerContext,
  versionIds: readonly number[],
): Promise<Map<number, number>> {
  if (versionIds.length === 0) return new Map();
  const rows = plainRows.parse(
    await tx.execute(sql`
      select m.plain_version_id, m.candidates from artifact_plain_match m
      where ${chainSql("m", chain)} and m.plain_version_id in ${inList(versionIds)} and m.match = 'ambiguous'`),
  );
  return new Map(rows.map((r) => [r.plain_version_id, r.candidates]));
}

/** The graph as the grouping and the limits see it: nodes by id, edges, and what each may hide. */
/** What a group node says before its members are counted. */
type GroupHead = Omit<GroupNode, "id" | "count" | "states" | "depth">;

/** A group the caller asked to expand: how to fold members back into it when the node cap leaves no room. */
interface ExpandedGroup {
  group: GroupHead;
  anchor: { id: string; role: Role };
  edgeKind: ProvenanceEdge["kind"];
  /** The members left visible, in the order the group gave them. */
  shown: readonly ProvenanceNode[];
}

interface Draft {
  nodes: Map<string, ProvenanceNode>;
  edges: ProvenanceEdge[];
  expanded: ExpandedGroup[];
}

const artifactOf = (d: Draft, nodeId: string): ArtifactNode | undefined => {
  const n = d.nodes.get(nodeId);
  return n?.type === "artifact" ? n : undefined;
};

/** How the members of a group hang on their anchor: edges anchor -> member (`outputs`) or member -> anchor (`inputs`). */
type Role = "inputs" | "outputs";

/**
 * The edges after a group hides `ids`: an edge of a member to the anchor or to another member is dropped
 * (the caller adds the one edge to the anchor); any other edge of a member now ends at the group, one per
 * other end and kind.
 */
function moveEdgesToGroup(
  edges: readonly ProvenanceEdge[],
  ids: ReadonlySet<string>,
  groupId: string,
  anchorId: string,
): ProvenanceEdge[] {
  const at = (nodeId: string): string => (ids.has(nodeId) ? groupId : nodeId);
  const dropped = (e: ProvenanceEdge): boolean => {
    const other = ids.has(e.from) ? e.to : e.from;
    return other === anchorId || ids.has(other);
  };
  const touched = edges.filter((e) => ids.has(e.from) || ids.has(e.to));
  const moved = new Map<string, ProvenanceEdge>();
  for (const e of touched.filter((t) => !dropped(t))) {
    const edge = { ...e, from: at(e.from), to: at(e.to) };
    const key = `${edge.from}|${edge.to}|${edge.kind}`;
    if (!moved.has(key)) moved.set(key, edge);
  }
  return [
    ...edges.filter((e) => !ids.has(e.from) && !ids.has(e.to)),
    ...moved.values(),
  ];
}

/** The group node for `hidden` members; with `known` (a remainder already there) the counts add up. */
function groupNodeOf(
  group: GroupHead,
  id: string,
  hidden: readonly ProvenanceNode[],
  known: ProvenanceNode | undefined,
): GroupNode {
  const before = known?.type === "group" ? known : undefined;
  const states: Partial<Record<VersionState, number>> = { ...before?.states };
  for (const m of hidden) {
    if (m.type === "artifact") {
      states[m.versionState] = (states[m.versionState] ?? 0) + 1;
    }
  }
  return {
    ...group,
    id,
    count: hidden.length + (before?.count ?? 0),
    states,
    depth: Math.min(...hidden.map((m) => m.depth), before?.depth ?? Infinity),
  };
}

/**
 * Hides the members of a group behind one `group` node: they leave the nodes, their edges to `anchor`
 * become one edge, and their other edges leave from the group. With `expanded`, the first `MAX_EXPANDED_GROUP`
 * members (by the order given) stay as they are.
 */
function hideMembers(
  d: Draft,
  group: GroupHead,
  members: readonly ProvenanceNode[],
  anchor: { id: string; role: Role },
  edgeKind: ProvenanceEdge["kind"],
  expanded: boolean,
): void {
  // A member another group already hides (an output of one step that is an input of the next) is counted once.
  const visible = members.filter((m) => d.nodes.has(m.id));
  if (
    visible.length < members.length &&
    visible.length <= PROVENANCE_GROUP_THRESHOLD
  )
    return;
  const hidden = expanded ? visible.slice(MAX_EXPANDED_GROUP) : visible;
  if (expanded) {
    d.expanded.push({
      group,
      anchor,
      edgeKind,
      shown: visible.slice(0, MAX_EXPANDED_GROUP),
    });
  }
  if (hidden.length === 0) return;
  const ids = new Set(hidden.map((m) => m.id));
  const id = `group:${group.groupKey}`;
  d.nodes.set(id, groupNodeOf(group, id, hidden, d.nodes.get(id)));
  const outputs = anchor.role === "outputs";
  const first = d.edges.find((e) =>
    outputs
      ? e.from === anchor.id && ids.has(e.to)
      : ids.has(e.from) && e.to === anchor.id,
  );
  // The edges between the anchor and the members become one; the other edges of a member leave from
  // (or arrive at) the group, one per other end, so the walk goes on past the group.
  d.edges = moveEdgesToGroup(d.edges, ids, id, anchor.id);
  for (const m of hidden) d.nodes.delete(m.id);
  if (!d.edges.some((e) => e.id === `${id}:edge`)) {
    d.edges.push({
      ...(first ?? emptyEdge()),
      id: `${id}:edge`,
      kind: edgeKind,
      from: outputs ? anchor.id : id,
      to: outputs ? id : anchor.id,
    });
  }
}

function emptyEdge(): ProvenanceEdge {
  return {
    id: "",
    from: "",
    to: "",
    kind: "derivation",
    confidence: null,
    ended: null,
    match: null,
  };
}

/** The artifact an edge puts on one side of a step, with the group it belongs to; none for any other edge. */
function siblingOf(
  d: Draft,
  e: ProvenanceEdge,
):
  | { key: string; anchor: string; role: Role; member: ArtifactNode }
  | undefined {
  if (e.kind !== "derivation") return undefined;
  const from = artifactOf(d, e.from);
  if (from !== undefined && !from.start && e.to.startsWith("step:")) {
    return {
      key: `${e.to}|in|${from.kind}`,
      anchor: e.to,
      role: "inputs",
      member: from,
    };
  }
  const to = artifactOf(d, e.to);
  if (to !== undefined && !to.start && e.from.startsWith("step:")) {
    return {
      key: `${e.from}|out|${to.kind}`,
      anchor: e.from,
      role: "outputs",
      member: to,
    };
  }
  return undefined;
}

/** Artifacts of one kind on one side of a step above the threshold become a group; a start node is never hidden. */
function groupArtifacts(d: Draft, expand: readonly string[]): void {
  const sides = new Map<
    string,
    {
      anchor: string;
      role: Role;
      kind: string;
      members: Map<string, ArtifactNode>;
    }
  >();
  for (const e of d.edges) {
    const sibling = siblingOf(d, e);
    if (sibling === undefined) continue;
    const side = sides.get(sibling.key) ?? {
      anchor: sibling.anchor,
      role: sibling.role,
      kind: sibling.member.kind,
      members: new Map<string, ArtifactNode>(),
    };
    side.members.set(sibling.member.id, sibling.member);
    sides.set(sibling.key, side);
  }
  for (const [key, side] of sides) {
    if (side.members.size <= PROVENANCE_GROUP_THRESHOLD) continue;
    const members = [...side.members.values()].sort(
      (a, b) =>
        a.ref.localeCompare(b.ref, "en") || a.id.localeCompare(b.id, "en"),
    );
    hideMembers(
      d,
      { type: "group", groupKey: key, of: "artifact", kind: side.kind },
      members,
      { id: side.anchor, role: side.role },
      "derivation",
      expand.includes(key),
    );
  }
}

/** The turns that read one artifact above the threshold become a group, newest first. */
function groupTurns(d: Draft, expand: readonly string[]): void {
  const readers = new Map<string, TurnNode[]>();
  for (const e of d.edges) {
    const turnNode = d.nodes.get(e.to);
    if (e.kind === "consumption" && turnNode?.type === "turn") {
      readers.set(e.from, [...(readers.get(e.from) ?? []), turnNode]);
    }
  }
  for (const [artifactId, turns] of readers) {
    if (turns.length <= PROVENANCE_GROUP_THRESHOLD) continue;
    const key = `turns|${artifactId}`;
    const sorted = [...turns].sort(
      (a, b) =>
        (b.startedAt ?? "").localeCompare(a.startedAt ?? "") ||
        a.turnRef.localeCompare(b.turnRef, "en"),
    );
    hideMembers(
      d,
      { type: "group", groupKey: key, of: "turn", kind: null },
      sorted,
      { id: artifactId, role: "outputs" },
      "consumption",
      expand.includes(key),
    );
  }
}

/** Siblings above the threshold become groups (7-3 E5). */
function groupSiblings(d: Draft, expand: readonly string[]): void {
  groupArtifacts(d, expand);
  groupTurns(d, expand);
}

/** Keeps the nodes joined to a start node by the edges that are left (the edges of a hidden member leave from its group, so none is cut off). */
function pruneToStart(d: Draft): void {
  const starts = [...d.nodes.values()].filter(
    (n) => n.type === "artifact" && n.start,
  );
  const next = new Map<string, string[]>();
  for (const e of d.edges) {
    next.set(e.from, [...(next.get(e.from) ?? []), e.to]);
    next.set(e.to, [...(next.get(e.to) ?? []), e.from]);
  }
  const reached = new Set(starts.map((n) => n.id));
  const queue = [...reached];
  for (let at = queue.shift(); at !== undefined; at = queue.shift()) {
    for (const to of next.get(at) ?? []) {
      if (!reached.has(to)) {
        reached.add(to);
        queue.push(to);
      }
    }
  }
  for (const id of [...d.nodes.keys()])
    if (!reached.has(id)) d.nodes.delete(id);
  d.edges = d.edges.filter((e) => reached.has(e.from) && reached.has(e.to));
}

const TYPE_ORDER: Record<ProvenanceNode["type"], number> = {
  artifact: 0,
  group: 1,
  step: 2,
  turn: 3,
};

/** The text a node sorts by after its depth and type: time then ref (the same request gives the same graph). */
function sortKey(n: ProvenanceNode): string {
  switch (n.type) {
    case "step":
      return `${n.startedAt}|${n.id}`;
    case "turn":
      return `${n.startedAt ?? ""}|${n.turnRef}`;
    case "group":
      return n.groupKey;
    case "artifact":
      return `${n.ref}|${n.versionKey ?? ""}|${n.id}`;
  }
}

/** Order of the nodes: depth, then type, then time and ref. */
function compareNodes(a: ProvenanceNode, b: ProvenanceNode): number {
  return (
    a.depth - b.depth ||
    TYPE_ORDER[a.type] - TYPE_ORDER[b.type] ||
    sortKey(a).localeCompare(sortKey(b), "en")
  );
}

/**
 * Folds the members of expanded groups that do not fit back into their group (a remainder group), so
 * the structure of the graph (steps, groups, the nodes on the path from the start) is never emptied by
 * the members of one group. The room for members is what the cap leaves after every other node.
 */
function foldExpandedOverCap(d: Draft): void {
  if (d.expanded.length === 0) return;
  const live = d.expanded.map((x) => ({
    ...x,
    shown: x.shown.filter((m) => d.nodes.has(m.id)),
  }));
  // A member can be shown by two groups (an output of one step, an input of the next): counted once.
  const members = [
    ...new Map(live.flatMap((x) => x.shown).map((m) => [m.id, m])).values(),
  ].sort(compareNodes);
  const base = d.nodes.size - members.length;
  let room = Math.max(0, MAX_PROVENANCE_NODES - base);
  // A group without a remainder node needs one more node when some of its members are folded.
  for (let again = true; again;) {
    const keep = new Set(members.slice(0, room).map((m) => m.id));
    const needed = live.filter(
      (x) =>
        x.shown.some((m) => !keep.has(m.id)) &&
        !d.nodes.has(`group:${x.group.groupKey}`),
    ).length;
    const next = Math.max(0, MAX_PROVENANCE_NODES - base - needed);
    again = next < room;
    room = next;
  }
  const keep = new Set(members.slice(0, room).map((m) => m.id));
  for (const x of live) {
    const folded = x.shown.filter((m) => !keep.has(m.id));
    if (folded.length === 0) continue;
    hideMembers(d, x.group, folded, x.anchor, x.edgeKind, false);
  }
}

/** At most `MAX_PROVENANCE_NODES` nodes, the nearest to the start first. */
function capNodes(d: Draft): void {
  foldExpandedOverCap(d);
  const kept = new Set(
    [...d.nodes.values()]
      .sort(compareNodes)
      .slice(0, MAX_PROVENANCE_NODES)
      .map((n) => n.id),
  );
  for (const id of [...d.nodes.keys()]) if (!kept.has(id)) d.nodes.delete(id);
  d.edges = d.edges.filter((e) => kept.has(e.from) && kept.has(e.to));
  pruneToStart(d);
}

/** An item that resolved to several artifact versions: each start node says how many candidates it has (AC8). */
function markAmbiguousStarts(
  d: Draft,
  candidates: readonly (Start & { match: ConsumptionMatch })[],
): void {
  if (candidates.length === 0) return;
  for (const [id, n] of d.nodes) {
    if (n.type === "artifact" && n.start && n.ambiguous === null) {
      d.nodes.set(id, { ...n, ambiguous: { candidates: candidates.length } });
    }
  }
}

const NO_FACTS: ArtifactFacts = {
  sourceTitle: null,
  sourceId: null,
  chunkOrdinal: null,
  dataSource: null,
};

/** `value` or `value_hash` for a plain artifact (the id of a hashed one is the sha256 of the value); null for a declared one. */
function plainOf(
  artifact: { kind: string; artifact_ref: string },
  version: { version_key: string } | undefined,
): ArtifactNode["plain"] {
  if (artifact.kind !== "") return null;
  return version?.version_key === `h:${artifact.artifact_ref}`
    ? "value_hash"
    : "value";
}

/** The node of a version of the walk with its facts; none for an artifact that vanished between reads. */
function artifactNodeOf(
  key: string,
  n: VersionNode,
  book: VersionBook,
  facts: ReadonlyMap<string, ArtifactFacts>,
  candidates: ReadonlyMap<number, number>,
): ArtifactNode | undefined {
  const artifact = book.artifacts.get(n.artifactId);
  if (artifact === undefined) return undefined;
  const version =
    n.versionId === null ? undefined : book.versions.get(n.versionId);
  const { state, nowLabel } = stateOf(book, n.artifactId, n.versionId);
  const seen =
    n.versionId === null ? null : ordinalOf(book, n.artifactId, n.versionId);
  return {
    id: key,
    type: "artifact",
    kind: artifact.kind,
    ref: artifact.artifact_ref,
    depth: n.depth,
    start: n.start,
    versionKey: version?.version_key ?? null,
    versionLabel: version?.version_label ?? null,
    versionOrdinal: seen?.ordinal ?? null,
    firstSeenAt: seen?.firstSeen ?? null,
    versionState: state,
    nowVersionLabel: nowLabel,
    namespaces: artifact.namespaces,
    plain: plainOf(artifact, version),
    ambiguous:
      n.match === "ambiguous"
        ? { candidates: candidates.get(n.versionId ?? 0) ?? 0 }
        : null,
    facts: facts.get(`${artifact.kind}\0${artifact.artifact_ref}`) ?? NO_FACTS,
    atRead: null,
  };
}

/** Adds the turns that read the artifacts of the graph, and the consumption edges to them. */
function addConsumptions(
  draft: Draft,
  consumed: readonly Consumption[],
  turnNodes: ReadonlyMap<number, Omit<TurnNode, "depth">>,
  direction: "backward" | "forward",
): void {
  for (const c of consumed) {
    const turnNode = turnNodes.get(c.turnId);
    const from = draft.nodes.get(c.nodeKey);
    if (turnNode === undefined || from === undefined) continue;
    const depth = direction === "forward" ? from.depth + 1 : from.depth;
    const existing = draft.nodes.get(turnNode.id);
    draft.nodes.set(turnNode.id, {
      ...turnNode,
      depth: existing === undefined ? depth : Math.min(existing.depth, depth),
    });
    draft.edges.push({
      id: `c:${turnNode.turnRef}:${c.nodeKey}`,
      from: c.nodeKey,
      to: turnNode.id,
      kind: "consumption",
      confidence: null,
      ended: null,
      match: c.match,
    });
  }
}

/** The nodes of the walk with their facts, and the consumption edges to the turns. */
async function describe(
  tx: TenantTx,
  chain: LedgerContext,
  walked: ReturnType<typeof graphOfRows>,
  consumptions: (
    artifactKeys: ReadonlyMap<number, string>,
  ) => Promise<Consumption[]>,
  direction: "backward" | "forward",
  hopsCut: boolean,
): Promise<Draft> {
  const { versions, steps } = walked;
  const artifactIds = [
    ...new Set([...versions.values()].map((n) => n.artifactId)),
  ];
  const book = await readVersionBook(tx, chain, artifactIds);
  const kinds = new Map(
    [...book.artifacts.values()].map((a) => [a.id, a.kind] as const),
  );
  const ambiguous = [...versions.values()].flatMap((n) =>
    n.match === "ambiguous" && n.versionId !== null ? [n.versionId] : [],
  );
  const forwardInputs = walked.edges
    .filter((e) => e.id.startsWith("i:") && direction === "forward" && !hopsCut)
    .map((e) => Number(e.id.slice(2)));
  const [facts, candidates, stepNodes, ended, consumed] = await Promise.all([
    readFacts(
      tx,
      chain,
      [...book.artifacts.values()].map((a) => ({
        kind: a.kind,
        ref: a.artifact_ref,
      })),
    ),
    readCandidates(tx, chain, ambiguous),
    readStepNodes(tx, chain, steps),
    readEnded(tx, chain, forwardInputs),
    consumptions(kinds),
  ]);
  const turnNodes = await readTurnNodes(tx, chain, [
    ...new Set(consumed.map((c) => c.turnId)),
  ]);
  const draft: Draft = { nodes: new Map(), edges: [], expanded: [] };
  for (const [key, n] of versions) {
    const node = artifactNodeOf(key, n, book, facts, candidates);
    if (node !== undefined) draft.nodes.set(key, node);
  }
  for (const s of stepNodes) draft.nodes.set(s.id, s);
  draft.edges = walked.edges.map((e) => {
    const endedWhy = e.id.startsWith("i:")
      ? ended.get(Number(e.id.slice(2)))
      : undefined;
    return endedWhy === undefined ? e : { ...e, ended: endedWhy };
  });
  addConsumptions(draft, consumed, turnNodes, direction);
  // An edge whose end is no node (an artifact that vanished between reads) is dropped, never invented.
  draft.edges = draft.edges.filter(
    (e) => draft.nodes.has(e.from) && draft.nodes.has(e.to),
  );
  return draft;
}

type ItemMatch = Start & { match: ConsumptionMatch };

/** Where the walk of a query starts, and what the start says of the item read (items only). */
interface Resolved {
  starts: Start[];
  startsCut: number;
  startMatch: ProvenanceGraph["start"]["match"];
  itemTurnId: number | null;
  itemMatches: readonly ItemMatch[];
  readAt: Awaited<ReturnType<typeof itemStart>>["readAt"];
}

/** The start nodes of a query by its kind: a read item, an artifact or a run. */
async function resolveStart(
  tx: TenantTx,
  chain: LedgerContext,
  query: ProvenanceQuery,
  direction: "backward" | "forward",
): Promise<Resolved> {
  const none = {
    startsCut: 0,
    startMatch: null,
    itemTurnId: null,
    itemMatches: [],
    readAt: null,
  } as const;
  if (query.start === "item") {
    const item = await itemStart(tx, chain, query);
    return {
      ...none,
      starts: item.starts,
      startMatch: item.starts[0]?.match ?? "none",
      itemTurnId: item.turnId,
      itemMatches: item.starts,
      readAt: item.readAt,
    };
  }
  if (query.start === "artifact") {
    return { ...none, starts: [await artifactStart(tx, chain, query)] };
  }
  const run = await runStart(tx, chain, query.run, direction);
  return { ...none, starts: run.starts, startsCut: run.cut };
}

/** The consumptions the item read matched in the graph, and for a forward walk the turns that read its nodes. */
async function readConsumptions(
  tx: TenantTx,
  chain: LedgerContext,
  graph: ReturnType<typeof graphOfRows>,
  kinds: ReadonlyMap<number, string>,
  direction: "backward" | "forward",
  resolved: Resolved,
): Promise<Consumption[]> {
  const readerTurn = resolved.itemTurnId;
  const fromItem: Consumption[] =
    readerTurn === null
      ? []
      : resolved.itemMatches.flatMap((m) =>
          [...graph.versions.entries()]
            .filter(
              ([, n]) =>
                n.start &&
                n.artifactId === m.artifactId &&
                (m.versionId === null ||
                  n.versionId === null ||
                  n.versionId === m.versionId),
            )
            .map(([key]) => ({
              nodeKey: key,
              turnId: readerTurn,
              match: m.match,
            })),
        );
  const forward =
    direction === "forward"
      ? await readConsumers(tx, chain, graph.versions, kinds)
      : [];
  const seen = new Set<string>();
  return [...fromItem, ...forward].filter((c) => {
    const key = `${c.nodeKey}|${c.turnId}`;
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
}

/**
 * The provenance graph of the query. 404 for a turn, call, item, run, artifact or version that does not
 * exist in the environment. An item that is in no graph (`resource`, `unverifiable:`) gives no nodes and
 * `start.match = "none"`.
 */
export async function readProvenance(
  tx: TenantTx,
  chain: LedgerContext,
  query: ProvenanceQuery,
): Promise<ProvenanceGraph> {
  await withoutJit(tx);
  const direction =
    query.direction ?? (query.start === "run" ? "forward" : "backward");
  const resolved = await resolveStart(tx, chain, query, direction);
  const { starts, startMatch, itemMatches } = resolved;
  const instrumented = await isInstrumented(tx, chain);
  if (starts.length === 0) {
    return {
      direction,
      nodes: [],
      edges: [],
      start: { match: startMatch },
      bounds: {
        depth: query.depth,
        depthReached: false,
        hopsCut: false,
        nodesCut: 0,
      },
      instrumented,
      chain: null,
    };
  }
  const walked = await walk(tx, chain, direction, starts, query.depth + 1);
  // The walk asks one level more than `depth` only to know `depthReached`: a limit hit there cuts nothing asked for.
  const inDepth = walked.filter((r) => r.depth <= query.depth);
  const hopsCut = inDepth.length > MAX_HOPS;
  const rows = inDepth.slice(0, MAX_HOPS);
  const depthReached = walked.some((r) => r.depth > query.depth);
  const graph = graphOfRows(rows, direction, starts);
  const draft = await describe(
    tx,
    chain,
    graph,
    (kinds) => readConsumptions(tx, chain, graph, kinds, direction, resolved),
    direction,
    hopsCut,
  );
  // The freshness of the chain at the read (7-4): only for an item of an instrumented environment, over
  // the nodes before they are grouped. A forward walk holds the descendants, not the chain the agent read.
  const fresh =
    query.start === "item" && direction === "backward" && instrumented
      ? await chainFreshness(tx, chain, {
          nodes: [...graph.versions.entries()].map(([key, n]) => ({
            key,
            artifactId: n.artifactId,
            versionId: n.versionId,
            depth: n.depth,
          })),
          stepIds: [...graph.steps.keys()],
          readAt: resolved.readAt,
          walkCut: depthReached || hopsCut,
          ambiguous: startMatch === "ambiguous",
        })
      : null;
  if (fresh !== null) {
    for (const [key, atRead] of fresh.atRead) {
      const node = draft.nodes.get(key);
      if (node?.type === "artifact") draft.nodes.set(key, { ...node, atRead });
    }
  }
  groupSiblings(draft, query.expand ?? []);
  markAmbiguousStarts(
    draft,
    itemMatches.filter((m) => m.match === "ambiguous"),
  );
  const grouped = draft.nodes.size;
  pruneToStart(draft);
  capNodes(draft);
  const nodesCut = grouped - draft.nodes.size + resolved.startsCut;
  return {
    direction,
    nodes: [...draft.nodes.values()].sort(compareNodes),
    edges: draft.edges.sort((a, b) => a.id.localeCompare(b.id, "en")),
    start: { match: startMatch },
    bounds: { depth: query.depth, depthReached, hopsCut, nodesCut },
    instrumented,
    chain: fresh?.freshness ?? null,
  };
}
