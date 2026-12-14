/**
 * The provenance graph of an item, an artifact or a pipeline run: the data side walked one hop at
 * a time over `span_artifact_ref` and `span_artifact_pair` (each hop narrowed to the artifacts of
 * the frontier, by the index on kind and ref), then what the response needs on top: node facts, the
 * consumption by turns, groups of siblings, the depth and node limits. There is no stored graph and
 * no recursive query: the walk is a loop of bounded reads. Every read pins the chain key. Holds no
 * content: ids, versions, declared names, counts and states.
 */
import { notFound } from "../errors";
import { sql } from "drizzle-orm";
import { inList } from "./slice.repo";
import { z } from "zod";
import {
  MAX_EXPANDED_GROUP,
  MAX_PROVENANCE_NODES,
  PROVENANCE_GROUP_THRESHOLD,
  type ArtifactFacts,
  type ArtifactNode,
  type ConsumptionMatch,
  type AtRead,
  type GroupNode,
  type LinkReason,
  type ProvenanceEdge,
  type ProvenanceGraph,
  type ProvenanceNode,
  type ProvenanceQuery,
  type StepNode,
  type TurnNode,
  type VersionState,
} from "#shared/provenance";
import { MAX_RUN_CHILDREN } from "#shared/pipelines";
import type { LedgerContext } from "../ledger";
import { chainFilter, latestVersionOf } from "../trace/trace.repo";
import { stableRef } from "../utils/ref";
import { dbOf, type Tx } from "../utils/tenant";
import { artifactStatesAt, liveVersionsOf } from "./artifact-state.repo";
import { chainFreshness } from "./chain-freshness.repo";
import { withoutJit } from "./lineage.repo";
import { isInstrumented } from "./pipelines.repo";
import { conversationRefOf, resolveTurnRef, turnRefOf } from "./refs.repo";
import {
  declaredOfStep,
  ISO,
  lineageStepOf,
  loadStepArtifacts,
  versionKeyOf,
  stepEdges,
  stepRow,
  stepRowsOf,
  supersededSteps,
  type LineageStep,
  type VersionRef,
  type StepArtifacts,
  type StepRow,
} from "./step-lineage.repo";
import {
  runOfSpans,
  tracesOfRunsSql,
  withRun,
  type RunOfSpan,
} from "./run-traces.repo";
import { labelTraces, MAX_TRACES_PER_LOAD } from "./trace-labels.repo";

/** Edges the walk may return (the extra one only tells the cut). */
const MAX_HOPS = 2000;
/** Spans one hop reads at most. */
const MAX_HOP_SPANS = 2000;
/** Reads of the artifacts reached that are looked up for consumption. */
const MAX_CONSUMERS = 50;
/** Start nodes a run gives at most. */
const MAX_RUN_STARTS = 100;

const notFoundOf = (what: string) => notFound(`${what} not found`);

/** A version of an artifact; `versionKey` `''` is the unknown version: it stands for every version. */
interface Start {
  kind: string;
  ref: string;
  versionKey: string;
}

/** The identity of a version node. */
const keyOf = (v: Start): string => `${v.kind}\0${v.ref}\0${v.versionKey}`;
const artifactKeyOf = (v: Pick<Start, "kind" | "ref">): string =>
  `${v.kind}\0${v.ref}`;

/** True when the two versions can be the same: the same artifact and a version both name, or one that is unknown. */
const sameVersion = (a: Start, b: Start): boolean =>
  a.kind === b.kind &&
  a.ref === b.ref &&
  (a.versionKey === "" || b.versionKey === "" || a.versionKey === b.versionKey);

/** One step of the walk: a latest span version with the artifacts it names. */
interface WalkStep {
  row: StepRow;
  step: LineageStep;
  artifacts: StepArtifacts;
}

const hopRows = z.array(
  z.object({ trace_id: z.string(), span_id: z.string() }),
);

/**
 * The steps that name any of `wanted` on one side (`directions`): the spans whose child rows match
 * (index on kind and ref), then their latest versions and what those versions name now.
 */
async function stepsNaming(
  tx: Tx,
  chain: LedgerContext,
  wanted: readonly Start[],
  directions: readonly ("input" | "output" | "document")[],
  runs: readonly string[] | null,
): Promise<{ steps: WalkStep[]; cut: boolean }> {
  if (wanted.length === 0) return { steps: [], cut: false };
  // A run's steps are those of its traces (a worker's spans carry no mark); who belongs is checked below.
  const inRuns =
    runs === null
      ? sql``
      : sql`and s.trace_id in (${tracesOfRunsSql(chain, runs)})`;
  const pairs = sql.join(
    [...new Map(wanted.map((w) => [`${w.kind}\0${w.ref}`, w])).values()].map(
      (w) => sql`(${w.kind}, ${w.ref})`,
    ),
    sql`, `,
  );
  // One row more than the cap tells the cut; the order makes the part kept the same on every read.
  const found = hopRows.parse(
    await dbOf(tx).execute(sql`
      select distinct s.trace_id, s.span_id
      from span_artifact_ref r join span s on s.id = r.span_id
      where ${chainFilter("r", chain)} and (r.artifact_kind, r.artifact_ref) in (${pairs})
        and r.direction in ${inList(directions)} ${inRuns}
      order by s.trace_id, s.span_id
      limit ${MAX_HOP_SPANS + 1}`),
  );
  const cut = found.length > MAX_HOP_SPANS;
  const spans = found.slice(0, MAX_HOP_SPANS);
  if (spans.length === 0) return { steps: [], cut };
  const rows = z.array(stepRow).parse(
    await dbOf(tx).execute(
      stepRowsOf(
        chain,
        sql`trace_id in ${inList([...new Set(spans.map((s) => s.trace_id))])}
          and span_id in ${inList([...new Set(spans.map((s) => s.span_id))])}`,
      ),
    ),
  );
  const wantedPairs = new Set(spans.map((s) => `${s.trace_id}/${s.span_id}`));
  // Without a run filter only the rows with no mark need their trace's run.
  const ofRun = await runOfSpans(tx, chain, [
    ...new Set(
      rows
        .filter((r) => runs !== null || r.pipeline_ref === null)
        .map((r) => r.trace_id),
    ),
  ]);
  const inRun = (r: StepRow): boolean => {
    if (runs === null) return true;
    const run = ofRun.get(r.trace_id)?.(r.span_id) ?? null;
    return run !== null && runs.includes(run);
  };
  // A worker's span has no mark: it takes the run of its trace, so the retry rule sees it.
  const latest = withRun(
    rows.filter(
      (r) => wantedPairs.has(`${r.trace_id}/${r.span_id}`) && inRun(r),
    ),
    ofRun,
  );
  const artifacts = await loadStepArtifacts(
    tx,
    chain,
    latest.map((r) => r.id),
  );
  return {
    steps: latest.flatMap((row) => {
      const a = artifacts.get(row.id);
      return a === undefined
        ? []
        : [{ row, step: lineageStepOf(row), artifacts: a }];
    }),
    cut,
  };
}

/** An edge of the walk, with the ends as versions. */
interface WalkEdge {
  kind: "input" | "output" | "unobserved";
  step: WalkStep | null;
  from: Start | null;
  to: Start | null;
  link: ProvenanceEdge["confidence"];
  depth: number;
  ended: ProvenanceEdge["ended"];
}

const versionOf = (a: VersionRef): Start => ({
  kind: a.kind,
  ref: a.ref,
  versionKey: a.versionKey,
});

const linkOf = (a: VersionRef): "declared" | "matched" =>
  a.kind === "" ? "matched" : "declared";

/** Why nothing came out of an input of a step, for the `input -> step` edges of a forward walk. */
function endedOf(w: WalkStep, input: VersionRef): ProvenanceEdge["ended"] {
  const edges = stepEdges(w.step, w.artifacts);
  const pairs = edges.filter(
    (e) => e.input !== undefined && e.output !== undefined,
  );
  const outputs = edges.filter(
    (e) => e.output !== undefined && e.input === undefined,
  );
  const produced = outputs.some((o) => {
    const key = keyOf(versionOf(o.output!));
    return (
      pairs.some(
        (p) =>
          keyOf(versionOf(p.input!)) === keyOf(versionOf(input)) &&
          keyOf(versionOf(p.output!)) === key,
      ) || !pairs.some((p) => keyOf(versionOf(p.output!)) === key)
    );
  });
  if (produced) return null;
  if (w.step.status === "failed") return "failed";
  return pairs.length > 0 ? "discarded" : "no_output";
}

/** The edges of one step as lists: its pairs, its output-only and its input-only ends. */
function splitEdges(w: WalkStep) {
  const all = stepEdges(w.step, w.artifacts);
  return {
    pairs: all.filter((e) => e.input !== undefined && e.output !== undefined),
    outputs: all.flatMap((e) =>
      e.output !== undefined && e.input === undefined ? [e.output] : [],
    ),
    inputs: all.flatMap((e) =>
      e.input !== undefined && e.output === undefined ? [e.input] : [],
    ),
  };
}

/**
 * True when a step of the level takes `from` as input and outputs `to` (a pair names both, or the
 * output has no pair at all): a declared route that joins the same two versions hides the
 * unobserved link an upsert gives for its document.
 */
function declaredRoute(
  steps: readonly WalkStep[],
  from: Start,
  to: Start,
): boolean {
  return steps.some((w) => {
    const { pairs, outputs, inputs } = splitEdges(w);
    if (!outputs.some((o) => keyOf(versionOf(o)) === keyOf(to))) return false;
    if (!inputs.some((i) => keyOf(versionOf(i)) === keyOf(from))) return false;
    const paired = pairs.filter(
      (p) => keyOf(versionOf(p.output!)) === keyOf(to),
    );
    return (
      paired.length === 0 ||
      paired.some((p) => keyOf(versionOf(p.input!)) === keyOf(from))
    );
  });
}

/** What one level of the walk shares: its steps, its depth, the edge sink and the frontier test. */
interface WalkLevel {
  steps: readonly WalkStep[];
  depth: number;
  add: (e: WalkEdge, far: Start | null) => void;
  hit: (v: VersionRef) => boolean;
}

const sameKey = (a: VersionRef, b: VersionRef): boolean =>
  keyOf(versionOf(a)) === keyOf(versionOf(b));

/** The edge sink of a walk: it drops an edge seen before and queues the far end of a new one. */
function edgeSink(
  edges: WalkEdge[],
  seenEdge: Set<string>,
  visited: Set<string>,
  next: Start[],
): WalkLevel["add"] {
  return (e, far) => {
    const id = `${e.kind}|${e.step?.row.span_ref ?? ""}|${e.from ? keyOf(e.from) : ""}|${e.to ? keyOf(e.to) : ""}`;
    if (seenEdge.has(id)) return;
    seenEdge.add(id);
    edges.push(e);
    if (far !== null && !visited.has(keyOf(far))) {
      visited.add(keyOf(far));
      next.push(far);
    }
  };
}

/** The `unobserved` edge of a backward walk: the document an upsert names for an output no declared route explains. */
function addUnobservedBackward(
  w: WalkStep,
  o: VersionRef,
  lv: WalkLevel,
): void {
  const doc = w.artifacts.documents[0];
  if (
    doc === undefined ||
    w.step.status === "failed" ||
    declaredRoute(lv.steps, versionOf(doc), versionOf(o))
  ) {
    return;
  }
  lv.add(
    {
      kind: "unobserved",
      step: null,
      from: versionOf(doc),
      to: versionOf(o),
      link: "unobserved",
      depth: lv.depth,
      ended: null,
    },
    versionOf(doc),
  );
}

/** One step of a backward level: the outputs on the frontier, the inputs that feed them and the upsert document. */
function walkBackward(w: WalkStep, lv: WalkLevel): void {
  const { pairs, outputs, inputs } = splitEdges(w);
  for (const o of outputs.filter(lv.hit)) {
    lv.add(
      {
        kind: "output",
        step: w,
        from: null,
        to: versionOf(o),
        link: linkOf(o),
        depth: lv.depth,
        ended: null,
      },
      null,
    );
    const paired = pairs.filter((p) => sameKey(p.output!, o));
    const feeding =
      paired.length > 0
        ? inputs.filter((i) => paired.some((p) => sameKey(p.input!, i)))
        : inputs;
    for (const i of feeding) {
      lv.add(
        {
          kind: "input",
          step: w,
          from: versionOf(i),
          to: null,
          link: linkOf(i),
          depth: lv.depth,
          ended: null,
        },
        versionOf(i),
      );
    }
    addUnobservedBackward(w, o, lv);
  }
}

/** One step of a forward level: the inputs on the frontier, the outputs they reach and the upsert outputs of a document. */
function walkForward(w: WalkStep, lv: WalkLevel): void {
  const { pairs, outputs, inputs } = splitEdges(w);
  for (const i of inputs.filter(lv.hit)) {
    lv.add(
      {
        kind: "input",
        step: w,
        from: versionOf(i),
        to: null,
        link: linkOf(i),
        depth: lv.depth,
        ended: endedOf(w, i),
      },
      null,
    );
    const paired = pairs.filter((p) => sameKey(p.input!, i));
    const reached = outputs.filter(
      (o) =>
        paired.some((p) => sameKey(p.output!, o)) ||
        !pairs.some((p) => sameKey(p.output!, o)),
    );
    for (const o of reached) {
      lv.add(
        {
          kind: "output",
          step: w,
          from: null,
          to: versionOf(o),
          link: linkOf(o),
          depth: lv.depth,
          ended: null,
        },
        versionOf(o),
      );
    }
  }
  if (w.step.status === "failed") return;
  for (const doc of w.artifacts.documents.filter(lv.hit)) {
    for (const o of outputs.filter(
      (x) => !declaredRoute(lv.steps, versionOf(doc), versionOf(x)),
    )) {
      lv.add(
        {
          kind: "unobserved",
          step: null,
          from: versionOf(doc),
          to: versionOf(o),
          link: "unobserved",
          depth: lv.depth,
          ended: null,
        },
        versionOf(o),
      );
    }
  }
}

/**
 * The walk, one bounded read per level. Backward: the steps that output the frontier, their inputs
 * that reach those outputs (a pair names both, or the output has no pair at all), and the document
 * an upsert names for chunks no chunk step names. Forward: the mirror image.
 */
async function walk(
  tx: Tx,
  chain: LedgerContext,
  direction: "backward" | "forward",
  starts: readonly Start[],
  depth: number,
  runs: readonly string[] | null,
): Promise<{ edges: WalkEdge[]; cut: boolean }> {
  const edges: WalkEdge[] = [];
  const seenEdge = new Set<string>();
  const visited = new Set(starts.map(keyOf));
  let frontier: Start[] = [...starts];
  const back = direction === "backward";
  const named: readonly ("input" | "output" | "document")[] = back
    ? ["output"]
    : ["input", "document"];
  const walkStep = back ? walkBackward : walkForward;
  let spansCut = false;
  for (let d = 1; d <= depth && frontier.length > 0; d++) {
    const found = await stepsNaming(tx, chain, frontier, named, runs);
    spansCut ||= found.cut;
    const next: Start[] = [];
    const level: WalkLevel = {
      steps: found.steps,
      depth: d,
      add: edgeSink(edges, seenEdge, visited, next),
      hit: (v) => frontier.some((f) => sameVersion(f, versionOf(v))),
    };
    for (const w of found.steps) walkStep(w, level);
    frontier = next;
    if (edges.length > MAX_HOPS) return { edges, cut: true };
  }
  return { edges, cut: spansCut };
}

/** A version node of the walk before its facts are read. */
interface VersionNode extends Start {
  depth: number;
  start: boolean;
  /** A step that names it, for the facts of its name. */
  via: WalkStep | null;
}

/** The artifacts the walk met with an unknown version: that version stands for them all. */
function openArtifacts(
  edges: readonly WalkEdge[],
  starts: readonly Start[],
): Set<string> {
  const open = new Set<string>();
  for (const e of edges) {
    for (const v of [e.from, e.to]) {
      if (v !== null && v.versionKey === "") open.add(artifactKeyOf(v));
    }
  }
  for (const s of starts) if (s.versionKey === "") open.add(artifactKeyOf(s));
  return open;
}

/** Registers the step of an edge at its shallowest depth; null for an edge with no step. */
function touchStep(
  steps: Map<string, { w: WalkStep; depth: number }>,
  e: WalkEdge,
): string | null {
  if (e.step === null) return null;
  const stepId = `step:${e.step.row.span_ref}`;
  const known = steps.get(stepId);
  steps.set(stepId, {
    w: e.step,
    depth: Math.min(known?.depth ?? e.depth, e.depth),
  });
  return stepId;
}

/** The node ids an edge joins: an input is `version -> step`, an output `step -> version`, an unobserved one `version -> version`. */
function endsOfEdge(
  e: WalkEdge,
  stepId: string | null,
  far: "from" | "to",
  touch: (v: Start, depth: number, w: WalkStep | null) => string,
): { from: string; to: string } {
  const near = e.depth - 1;
  if (e.kind === "input") {
    return {
      from: touch(e.from!, far === "from" ? e.depth : near, e.step),
      to: stepId!,
    };
  }
  if (e.kind === "output") {
    return {
      from: stepId!,
      to: touch(e.to!, far === "to" ? e.depth : near, e.step),
    };
  }
  return {
    from: touch(e.from!, far === "from" ? e.depth : near, null),
    to: touch(e.to!, far === "to" ? e.depth : near, null),
  };
}

/** The graph the walk edges describe: version nodes by id, step nodes, edges, depths. */
function graphOfEdges(
  chain: LedgerContext,
  edges: readonly WalkEdge[],
  direction: "backward" | "forward",
  starts: readonly Start[],
) {
  const idOf = (v: Start): string =>
    `artifact:${stableRef(chain.environmentId, v.kind, v.ref, v.versionKey)}`;
  const open = openArtifacts(edges, starts);
  const fold = (v: Start): Start =>
    open.has(artifactKeyOf(v)) ? { ...v, versionKey: "" } : v;
  const versions = new Map<string, VersionNode>();
  const steps = new Map<string, { w: WalkStep; depth: number }>();
  const outEdges: ProvenanceEdge[] = [];
  const far = direction === "forward" ? "to" : "from";
  const touch = (v0: Start, depth: number, w: WalkStep | null): string => {
    const v = fold(v0);
    const id = idOf(v);
    const known = versions.get(id);
    if (known === undefined) {
      versions.set(id, { ...v, depth, start: false, via: w });
    } else {
      known.depth = Math.min(known.depth, depth);
      known.via ??= w;
    }
    return id;
  };
  for (const e of edges) {
    const { from, to } = endsOfEdge(e, touchStep(steps, e), far, touch);
    outEdges.push({
      id: `${e.kind[0]}:${from}>${to}`,
      from,
      to,
      kind: "derivation",
      confidence: e.link,
      ended: e.kind === "input" ? e.ended : null,
      match: null,
    });
  }
  for (const s of starts) {
    const sv = fold(s);
    const hits = [...versions.values()].filter((n) => sameVersion(n, sv));
    for (const n of hits) n.start = true;
    if (hits.length === 0) {
      versions.set(idOf(sv), { ...sv, depth: 0, start: true, via: null });
    }
  }
  return { versions, steps, edges: outEdges };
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

/** Siblings above the threshold become groups. */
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

/**
 * At most `MAX_PROVENANCE_NODES` nodes: the structure (artifacts, groups, steps) nearest to the start
 * first, then the turns that read it (a turn is a leaf: it never pushes a step out). The turn of the
 * item the graph starts from (`own`) is never cut.
 */
function capNodes(d: Draft, own: string | null): void {
  foldExpandedOverCap(d);
  const rank = (n: ProvenanceNode): number => {
    if (n.id === own) return 0;
    return n.type === "turn" ? 2 : 1;
  };
  const kept = new Set(
    [...d.nodes.values()]
      .sort((a, b) => rank(a) - rank(b) || compareNodes(a, b))
      .slice(0, MAX_PROVENANCE_NODES)
      .map((n) => n.id),
  );
  for (const id of [...d.nodes.keys()]) if (!kept.has(id)) d.nodes.delete(id);
  d.edges = d.edges.filter((e) => kept.has(e.from) && kept.has(e.to));
  pruneToStart(d);
}

const NO_FACTS: ArtifactFacts = {
  sourceTitle: null,
  sourceId: null,
  chunkOrdinal: null,
  dataSource: null,
};

/** The step kinds that write each kind of artifact: only those give it a namespace (the writer's service name). */
const WRITERS: Readonly<Record<string, readonly string[]>> = {
  chunk: ["upsert", "delete"],
  document: ["parse"],
  record: ["data-write"],
};

/** `value` or `value_hash` for a plain artifact (the id of a hashed one is the sha256 of the value); null for a declared one. */
function plainOf(n: Start): ArtifactNode["plain"] {
  if (n.kind !== "") return null;
  return n.versionKey === `h:${n.ref}` ? "value_hash" : "value";
}

/** What a visible name is made of, from the step that names the artifact (its declared source id, the place in its list). */
function factsOf(n: VersionNode): ArtifactFacts {
  const via = n.via;
  if (n.kind === "document" || n.kind === "record") {
    return { ...NO_FACTS, sourceId: n.ref };
  }
  if (n.kind !== "chunk" || via === null) return NO_FACTS;
  const place = [...via.artifacts.outputs, ...via.artifacts.inputs].find(
    (a) => a.kind === n.kind && a.ref === n.ref,
  );
  return {
    ...NO_FACTS,
    sourceId: via.row.step_source_id,
    chunkOrdinal:
      via.step.kind === "chunk" && place !== undefined
        ? place.position + 1
        : null,
  };
}

/** Writers (`service.name`) of each artifact among the steps of the walk. */
function namespacesOf(
  steps: ReadonlyMap<string, { w: WalkStep }>,
): Map<string, string[]> {
  const out = new Map<string, Set<string>>();
  for (const { w } of steps.values()) {
    const service = w.row.service_name;
    if (service === null || w.step.status === "failed") continue;
    for (const a of [...w.artifacts.outputs, ...w.artifacts.inputs]) {
      if (!WRITERS[a.kind]?.includes(w.step.kind ?? "")) continue;
      const key = artifactKeyOf(a);
      out.set(key, (out.get(key) ?? new Set()).add(service));
    }
  }
  return new Map([...out].map(([k, v]) => [k, [...v].sort()]));
}

function artifactNodeOf(
  id: string,
  n: VersionNode,
  namespaces: ReadonlyMap<string, string[]>,
): ArtifactNode {
  return {
    id,
    type: "artifact",
    kind: n.kind,
    ref: n.ref,
    depth: n.depth,
    start: n.start,
    versionKey: n.versionKey === "" ? null : n.versionKey,
    versionLabel: n.versionKey.startsWith("v:") ? n.versionKey.slice(2) : null,
    versionOrdinal: null,
    firstSeenAt: null,
    versionState: "unknown",
    nowVersionLabel: null,
    namespaces: namespaces.get(artifactKeyOf(n)) ?? [],
    plain: plainOf(n),
    ambiguous: null,
    facts: factsOf(n),
    atRead: null,
  };
}

function stepNodeOf(
  w: WalkStep,
  depth: number,
  superseded: ReadonlySet<number>,
  runOf: RunOfSpan | undefined,
): StepNode {
  const r = w.row;
  return {
    id: `step:${r.span_ref}`,
    type: "step",
    name: r.step_name,
    status: w.step.status,
    superseded: superseded.has(r.id),
    attempt: r.step_attempt,
    startedAt: r.started_iso ?? "",
    endedAt: r.ended_iso,
    serviceName: r.service_name,
    runRef: runOf?.(r.span_id) ?? r.pipeline_ref,
    traceId: r.trace_id,
    spanId: r.span_id,
    declared: declaredOfStep(r),
    depth,
  };
}

/** A turn that read an artifact of the graph, and how its item resolved to the artifact. */
interface Consumption {
  nodeId: string;
  turn: Omit<TurnNode, "depth">;
  match: ConsumptionMatch;
}

const docRows = z.array(
  z.object({
    id: z.coerce.number(),
    trace_id: z.string(),
    span_id: z.string(),
    item_ref: z.string(),
    kind: z.string(),
    content_hash: z.string().nullable(),
    text_hash: z.string().nullable(),
  }),
);

/** The turn node of a turn `labelTrace` found: nothing but ids, rank unknown (it is not a fact of one trace). */
function turnNodeOf(
  environmentId: string,
  traceId: string,
  t: {
    turnSpanId: string;
    startedAt: string | null;
    conversation: { value: string | null };
  },
): Omit<TurnNode, "depth"> {
  const ref = turnRefOf({ traceId, spanId: t.turnSpanId });
  return {
    id: `turn:${ref}`,
    type: "turn",
    turnRef: ref,
    seq: null,
    conversationRef:
      t.conversation.value === null
        ? null
        : conversationRefOf(environmentId, t.conversation.value),
    conversationTitle: null,
    conversationStartedAt: null,
    startedAt:
      t.startedAt === null ? null : new Date(t.startedAt).toISOString(),
  };
}

/** The labelled traces by id, read in batches of {@link MAX_TRACES_PER_LOAD}. */
async function loadLabelled(
  tx: Tx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<Awaited<ReturnType<typeof labelTraces>>> {
  const traces = new Map<
    string,
    Awaited<ReturnType<typeof labelTraces>> extends Map<string, infer T>
      ? T
      : never
  >();
  for (let i = 0; i < traceIds.length; i += MAX_TRACES_PER_LOAD) {
    for (const [id, t] of await labelTraces(
      tx,
      chain,
      traceIds.slice(i, i + MAX_TRACES_PER_LOAD),
    )) {
      traces.set(id, t);
    }
  }
  return traces;
}

/** The shallowest graph node (id and node) a retrieved item stands for, given the hash it carries. */
function consumerNodeOf<N extends VersionNode>(
  nodes: readonly (readonly [string, N])[],
  r: { kind: string; item_ref: string },
  hash: string | null,
): readonly [string, N] | undefined {
  return nodes
    .filter(([, n]) => n.kind === r.kind && n.ref === r.item_ref)
    .filter(
      ([, n]) =>
        n.versionKey === "" || hash === null || n.versionKey === `h:${hash}`,
    )
    .sort((a, b) => a[1].depth - b[1].depth)[0];
}

/**
 * The turns that read a chunk or record of the graph (the last hop of a forward walk): the
 * retrieved items that name it (`span_document`, by item id), their spans' latest versions, and the
 * turn `labelTrace` gives each span.
 */
async function readConsumers(
  tx: Tx,
  chain: LedgerContext,
  versions: ReadonlyMap<string, VersionNode>,
): Promise<{ items: Consumption[]; cut: boolean }> {
  const nodes = [...versions.entries()].filter(([, n]) =>
    ["chunk", "record"].includes(n.kind),
  );
  if (nodes.length === 0) return { items: [], cut: false };
  const refs = [...new Set(nodes.map(([, n]) => n.ref))];
  const raw = docRows.parse(
    await dbOf(tx).execute(
      latestVersionOf(
        sql`select s.*, d.item_ref, d.kind as doc_kind, d.content_hash, d.text_hash
            from span_document d join span s on s.id = d.span_id
            where ${chainFilter("d", chain)} and d.item_ref in ${inList(refs)}
            order by s.trace_id, s.span_id, d.rank
            limit ${MAX_CONSUMERS * 4 + 1}`,
        sql`n.id, n.trace_id, n.span_id, n.item_ref, n.doc_kind as kind, n.content_hash, n.text_hash`,
      ),
    ),
  );
  let cut = raw.length > MAX_CONSUMERS * 4;
  const traceIds = [...new Set(raw.map((r) => r.trace_id))];
  const traces = await loadLabelled(tx, chain, traceIds);
  const out: Consumption[] = [];
  const seen = new Set<string>();
  for (const r of raw) {
    const trace = traces.get(r.trace_id);
    const turnId = trace?.labels.spans.get(r.span_id)?.turn.value ?? null;
    const turn = trace?.labels.turns.find((t) => t.turnSpanId === turnId);
    if (trace === undefined || turn === undefined) continue;
    const hash = r.text_hash ?? r.content_hash;
    const hit = consumerNodeOf(nodes, r, hash);
    if (hit === undefined) continue;
    const node = turnNodeOf(chain.environmentId, r.trace_id, turn);
    const key = `${hit[0]}|${node.id}`;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push({
      nodeId: hit[0],
      turn: node,
      match: hit[1].versionKey !== "" && hash !== null ? "version" : "artifact",
    });
    if (out.length >= MAX_CONSUMERS) {
      cut = true;
      break;
    }
  }
  return { items: out, cut };
}

/** Adds the turns that read the artifacts of the graph, and the consumption edges to them. */
function addConsumptions(
  draft: Draft,
  consumed: readonly Consumption[],
  direction: "backward" | "forward",
): void {
  for (const c of consumed) {
    const from = draft.nodes.get(c.nodeId);
    if (from === undefined) continue;
    const depth = direction === "forward" ? from.depth + 1 : from.depth;
    const existing = draft.nodes.get(c.turn.id);
    draft.nodes.set(c.turn.id, {
      ...c.turn,
      depth: existing === undefined ? depth : Math.min(existing.depth, depth),
    });
    draft.edges.push({
      id: `c:${c.turn.turnRef}:${c.nodeId}`,
      from: c.nodeId,
      to: c.turn.id,
      kind: "consumption",
      confidence: null,
      ended: null,
      match: c.match,
    });
  }
}

/** The start nodes of a query and what the start says of the item read. */
interface Resolved {
  starts: Start[];
  startsCut: number;
  /** The start read only part of the steps it needed (a run of more than `MAX_HOP_SPANS` steps). */
  stepsCut: boolean;
  /** The runs whose steps the walk may take (a run start: the run and its child runs); null for every run. */
  runs: readonly string[] | null;
  startMatch: ProvenanceGraph["start"]["match"];
  /** The turn that read the item (items only). */
  itemTurn: Omit<TurnNode, "depth"> | null;
  /** When the item was read: ISO for the response and exact text for SQL; null when no time is known. */
  readAt: { iso: string; exact: string } | null;
}

const NONE = {
  startsCut: 0,
  stepsCut: false,
  runs: null,
  startMatch: null,
  itemTurn: null,
  readAt: null,
} as const;

/** True when some step names the artifact (`kind`, `ref`): an artifact no step names is in no graph. */
async function isNamed(
  tx: Tx,
  chain: LedgerContext,
  kind: string,
  ref: string,
): Promise<boolean> {
  const rows = await dbOf(tx).execute(sql`
    select 1 as one from span_artifact_ref r
    where ${chainFilter("r", chain)} and r.artifact_kind = ${kind} and r.artifact_ref = ${ref} limit 1`);
  return rows.length > 0;
}

const itemSpanRows = z.array(
  z.object({
    id: z.coerce.number(),
    started_text: z.string().nullable(),
    started_iso: z.string().nullable(),
  }),
);
const itemDocRows = z.array(
  z.object({
    kind: z.string(),
    item_ref: z.string(),
    content_hash: z.string().nullable(),
    text_hash: z.string().nullable(),
    version: z.string().nullable(),
  }),
);

/** When the call read the item, as the ISO time and the exact text; null when the call has no start. */
function readAtOf(call: {
  started_iso: string | null;
  started_text: string | null;
}): { iso: string; exact: string } | null {
  if (call.started_iso === null || call.started_text === null) return null;
  return { iso: call.started_iso, exact: call.started_text };
}

/** The version key a read item declares: a record's version, a chunk's hash, or `""` for none. */
function itemVersionKey(
  item: { kind: string; version: string | null },
  hash: string | null,
): string {
  if (item.kind === "record" && item.version !== null) {
    return `v:${item.version}`;
  }
  if (item.kind === "chunk" && hash !== null) return `h:${hash}`;
  return "";
}

/** How a start with no declared version matches the `live` versions: none, one or several. */
function liveMatchOf(count: number): "artifact" | "live" | "ambiguous" {
  if (count === 0) return "artifact";
  return count === 1 ? "live" : "ambiguous";
}

/** The start of an `item` query: the artifact the retrieved item stands for and the turn that read it. */
async function itemStart(
  tx: Tx,
  chain: LedgerContext,
  query: Extract<ProvenanceQuery, { start: "item" }>,
): Promise<Resolved> {
  const turn = await resolveTurnRef(tx, chain, query.turn);
  if (turn === null) throw notFoundOf("Turn");
  const [call] = itemSpanRows.parse(
    await dbOf(tx).execute(
      latestVersionOf(
        sql`select * from span where ${chainFilter("span", chain)} and trace_id = ${turn.key.traceId} and span_ref = ${query.call}`,
        sql`n.id, n.started_at::text as started_text, ${ISO("n.started_at")} as started_iso`,
      ),
    ),
  );
  if (call === undefined) throw notFoundOf("Tool call");
  const [item] = itemDocRows.parse(
    await dbOf(tx).execute(sql`
      select d.kind, d.item_ref, d.content_hash, d.text_hash,
             d.declared ->> 'ctxflow.source_version' as version
      from span_document d
      where ${chainFilter("d", chain)} and d.span_id = ${call.id} and d.rank = ${query.rank}`),
  );
  if (item === undefined) throw notFoundOf("Item");
  const readAt = readAtOf(call);
  const itemTurn = turnNodeOf(chain.environmentId, turn.key.traceId, turn.turn);
  const inGraph =
    (item.kind === "chunk" || item.kind === "record") &&
    (await isNamed(tx, chain, item.kind, item.item_ref));
  if (!inGraph) {
    return { ...NONE, starts: [], startMatch: "none", itemTurn, readAt };
  }
  const hash = item.text_hash ?? item.content_hash;
  const versionKey = itemVersionKey(item, hash);
  if (versionKey !== "") {
    return {
      ...NONE,
      starts: [{ kind: item.kind, ref: item.item_ref, versionKey }],
      startMatch: "version",
      itemTurn,
      readAt,
    };
  }
  // No version declared: the versions live now (one: `live`; several: `ambiguous`; none: the artifact).
  const live = await liveVersionsOf(tx, chain, item.kind, item.item_ref);
  return {
    ...NONE,
    starts:
      live.length === 0
        ? [{ kind: item.kind, ref: item.item_ref, versionKey: "" }]
        : live.map((v) => ({
            kind: item.kind,
            ref: item.item_ref,
            versionKey: v,
          })),
    startMatch: liveMatchOf(live.length),
    itemTurn,
    readAt,
  };
}

/** The start of an `artifact` query. A version key that names no version of the artifact is a 404. */
async function artifactStart(
  tx: Tx,
  chain: LedgerContext,
  query: Extract<ProvenanceQuery, { start: "artifact" }>,
): Promise<Start> {
  // The versions the steps name, newest write first.
  const rows = z
    .array(
      z.object({
        version_label: z.string().nullable(),
        version_hash: z.string().nullable(),
      }),
    )
    .parse(
      await dbOf(tx).execute(sql`
        select r.version_label, r.version_hash
        from span_artifact_ref r join span s on s.id = r.span_id
        where ${chainFilter("r", chain)} and r.artifact_kind = ${query.kind} and r.artifact_ref = ${query.ref}
        group by r.version_label, r.version_hash
        order by max(coalesce(s.ended_at, s.started_at)) desc nulls last, r.version_label nulls last, r.version_hash nulls last
        limit 500`),
    );
  if (rows.length === 0) throw notFoundOf("Artifact");
  const keys = rows.map((r) => versionKeyOf(r.version_label, r.version_hash));
  if (query.version !== undefined && !keys.includes(query.version)) {
    throw notFoundOf("Version");
  }
  // With no version: the newest one the steps name (a plain value has none: `''`).
  const newest = keys.find((k) => k !== "") ?? "";
  return {
    kind: query.kind,
    ref: query.ref,
    versionKey: query.version ?? newest,
  };
}

/** An end of a run step that no pair joins: the step and the version. */
interface RunEnd {
  step: number;
  v: Start;
}

/** The input-only and the output-only ends of the steps of a run. */
function runEnds(
  rows: readonly z.infer<typeof stepRow>[],
  artifacts: Awaited<ReturnType<typeof loadStepArtifacts>>,
): { ins: RunEnd[]; outs: RunEnd[] } {
  const ins: RunEnd[] = [];
  const outs: RunEnd[] = [];
  for (const r of rows) {
    const a = artifacts.get(r.id);
    if (a === undefined) continue;
    for (const e of stepEdges(lineageStepOf(r), a)) {
      if (e.input !== undefined && e.output === undefined) {
        ins.push({ step: r.id, v: versionOf(e.input) });
      }
      if (e.output !== undefined && e.input === undefined) {
        outs.push({ step: r.id, v: versionOf(e.output) });
      }
    }
  }
  return { ins, outs };
}

/** The ends a run starts from: the ones taken from outside and those of its entry steps (forward), or the mirror image (backward). */
function pickRunStarts(
  direction: "backward" | "forward",
  ins: readonly RunEnd[],
  outs: readonly RunEnd[],
): Start[] {
  const taken = (x: Start, by: readonly RunEnd[]) =>
    by.some((y) => sameVersion(x, y.v));
  if (direction === "forward") {
    return [
      ...ins.filter((i) => !taken(i.v, outs)).map((i) => i.v),
      ...outs
        .filter((o) => !ins.some((i) => i.step === o.step))
        .map((o) => o.v),
    ];
  }
  return [
    ...outs.filter((o) => !taken(o.v, ins)).map((o) => o.v),
    ...ins.filter((i) => !outs.some((o) => o.step === i.step)).map((i) => i.v),
  ];
}

/**
 * The start of a `run` query. Forward: the artifacts the run takes from outside and the ones its
 * entry steps (no inputs) produce; backward: the artifacts it leaves unused and the inputs of its
 * exit steps (no outputs). With none of those (a closed cycle), every artifact of the run.
 */
async function runStart(
  tx: Tx,
  chain: LedgerContext,
  runRef: string,
  direction: "backward" | "forward",
): Promise<{ starts: Start[]; cut: number; stepsCut: boolean }> {
  const known = await dbOf(tx).execute(
    sql`select 1 from span where ${chainFilter("span", chain)} and pipeline_ref = ${runRef} limit 1`,
  );
  if (known.length === 0) throw notFoundOf("Run");
  // The steps and lineage spans of the run's traces: a worker's spans carry no mark.
  const inTraces = z.array(stepRow).parse(
    await dbOf(tx).execute(
      stepRowsOf(
        chain,
        sql`trace_id in (${tracesOfRunsSql(chain, [runRef])})
          and (step_name is not null or step_kind is not null)`,
      ),
    ),
  );
  const ofRun = await runOfSpans(tx, chain, [
    ...new Set(inTraces.map((r) => r.trace_id)),
  ]);
  const all = inTraces.filter(
    (r) => ofRun.get(r.trace_id)?.(r.span_id) === runRef,
  );
  // The steps in start order, the first `MAX_HOP_SPANS`: the same ones on every read.
  const rows = [...all]
    .sort(
      (a, b) =>
        (a.started_text ?? "").localeCompare(b.started_text ?? "", "en") ||
        a.span_ref.localeCompare(b.span_ref, "en"),
    )
    .slice(0, MAX_HOP_SPANS);
  const artifacts = await loadStepArtifacts(
    tx,
    chain,
    rows.map((r) => r.id),
  );
  const { ins, outs } = runEnds(rows, artifacts);
  const picked = pickRunStarts(direction, ins, outs);
  const chosen = picked.length > 0 ? picked : [...ins, ...outs].map((x) => x.v);
  const unique = new Map(chosen.map((v) => [keyOf(v), v]));
  const sorted = [...unique.values()].sort((a, b) =>
    keyOf(a).localeCompare(keyOf(b), "en"),
  );
  return {
    starts: sorted.slice(0, MAX_RUN_STARTS),
    cut: Math.max(0, sorted.length - MAX_RUN_STARTS),
    stepsCut: all.length > MAX_HOP_SPANS,
  };
}

/** Levels of child runs a run graph follows. */
const MAX_RUN_DEPTH = 5;

/**
 * `runRef` and its child runs (`pipeline_parent_ref`), a level at a time, at most `MAX_RUN_CHILDREN`
 * of each level and `MAX_RUN_DEPTH` levels. `cut` says a limit left child runs out.
 */
async function runFamily(
  tx: Tx,
  chain: LedgerContext,
  runRef: string,
): Promise<{ runs: string[]; cut: boolean }> {
  const family = new Set([runRef]);
  let level = [runRef];
  let cut = false;
  // The child runs of `parents` that are not in the family yet (a run that names itself as parent takes no slot).
  const childrenOf = (parents: readonly string[], limit: number) =>
    dbOf(tx).execute(sql`
      select pipeline_ref from span
      where ${chainFilter("span", chain)} and pipeline_parent_ref in ${inList(parents)}
        and pipeline_ref is not null and pipeline_ref not in ${inList([...family])}
      group by pipeline_ref
      order by min(started_at) nulls last, pipeline_ref
      limit ${limit}`);
  for (let d = 0; d < MAX_RUN_DEPTH && level.length > 0; d++) {
    const rows = z
      .array(z.object({ pipeline_ref: z.string() }))
      .parse(await childrenOf(level, MAX_RUN_CHILDREN + 1));
    cut ||= rows.length > MAX_RUN_CHILDREN;
    level = rows.slice(0, MAX_RUN_CHILDREN).map((r) => r.pipeline_ref);
    for (const r of level) family.add(r);
  }
  // The last level may still have child runs below it: one probe says so.
  if (level.length > 0 && !cut) {
    cut = (await childrenOf(level, 1)).length > 0;
  }
  return { runs: [...family], cut };
}

/** The start nodes of a query by its kind: a read item, an artifact or a run. */
async function resolveStart(
  tx: Tx,
  chain: LedgerContext,
  query: ProvenanceQuery,
  direction: "backward" | "forward",
): Promise<Resolved> {
  if (query.start === "item") return itemStart(tx, chain, query);
  if (query.start === "artifact") {
    return { ...NONE, starts: [await artifactStart(tx, chain, query)] };
  }
  const run = await runStart(tx, chain, query.run, direction);
  const family = await runFamily(tx, chain, query.run);
  return {
    ...NONE,
    starts: run.starts,
    startsCut: run.cut,
    stepsCut: run.stepsCut || family.cut,
    runs: family.runs,
  };
}

/** The state a version has now, by the reason of its verdict. */
const VERSION_STATE_OF_REASON: Partial<Record<LinkReason, VersionState>> = {
  latest_at_read: "current",
  deleted: "deleted",
  newer_version: "replaced",
};

/** How the turn that read an item matches the graph: the start match, or `artifact` when it names no version. */
function consumptionMatchOf(
  startMatch: Resolved["startMatch"],
): ConsumptionMatch {
  if (
    startMatch === "version" ||
    startMatch === "live" ||
    startMatch === "ambiguous"
  ) {
    return startMatch;
  }
  return "artifact";
}

/** Sets on each artifact node the state of its version now and the label of the version that replaced it. */
function applyNowStates(
  draft: Draft,
  states: Awaited<ReturnType<typeof artifactStatesAt>>,
): void {
  for (const [id, v] of states) {
    const node = draft.nodes.get(id);
    if (node === undefined || node.type !== "artifact") continue;
    node.versionState = VERSION_STATE_OF_REASON[v.reason] ?? "unknown";
    node.nowVersionLabel =
      v.reason === "newer_version" ? v.newerVersionLabel : null;
  }
}

/** Flags the start nodes of a start that matched several live versions. */
function markAmbiguousStarts(draft: Draft, candidates: number): void {
  for (const n of draft.nodes.values()) {
    if (n.type === "artifact" && n.start) n.ambiguous = { candidates };
  }
}

/** The consumptions of the turn that read an item: one per start node of the graph. */
function startConsumptions(
  versions: ReadonlyMap<string, VersionNode>,
  itemTurn: Resolved["itemTurn"],
  startMatch: Resolved["startMatch"],
): Consumption[] {
  if (itemTurn === null) return [];
  const match = consumptionMatchOf(startMatch);
  return [...versions]
    .filter(([, n]) => n.start)
    .map(([nodeId]) => ({ nodeId, turn: itemTurn, match }));
}

/** Sets on each artifact node its verdict at the time the item was read. */
function applyAtRead(draft: Draft, atRead: ReadonlyMap<string, AtRead>): void {
  for (const [id, v] of atRead) {
    const node = draft.nodes.get(id);
    if (node?.type === "artifact") node.atRead = v;
  }
}

/**
 * The provenance graph of the query. 404 for a turn, call, item, run, artifact or version that does
 * not exist in the environment. An item that is in no graph (`resource`, `unverifiable:`) gives no
 * nodes and `start.match = "none"`.
 */
export async function readProvenance(
  tx: Tx,
  chain: LedgerContext,
  query: ProvenanceQuery,
): Promise<ProvenanceGraph> {
  await withoutJit(tx);
  const direction =
    query.direction ?? (query.start === "run" ? "forward" : "backward");
  const resolved = await resolveStart(tx, chain, query, direction);
  const { starts, startMatch } = resolved;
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
  // One level more than `depth` only tells `depthReached`; a limit hit there cuts nothing asked for.
  const walked = await walk(
    tx,
    chain,
    direction,
    starts,
    query.depth + 1,
    resolved.runs,
  );
  const inDepth = walked.edges.filter((e) => e.depth <= query.depth);
  let hopsCut = inDepth.length > MAX_HOPS || walked.cut || resolved.stepsCut;
  const rows = inDepth.slice(0, MAX_HOPS);
  const depthReached = walked.edges.some((e) => e.depth > query.depth);
  const graph = graphOfEdges(chain, rows, direction, starts);
  const stepList = [...graph.steps.values()].map((s) => s.w);
  const lineage = stepList.map((w) => w.step);
  const artifactsOf = new Map(stepList.map((w) => [w.row.id, w.artifacts]));
  const superseded = supersededSteps(lineage, artifactsOf);
  const namespaces = namespacesOf(graph.steps);
  const draft: Draft = { nodes: new Map(), edges: graph.edges, expanded: [] };
  for (const [id, n] of graph.versions) {
    draft.nodes.set(id, artifactNodeOf(id, n, namespaces));
  }
  const runOfTrace = await runOfSpans(tx, chain, [
    ...new Set(stepList.map((w) => w.row.trace_id)),
  ]);
  for (const [id, s] of graph.steps) {
    draft.nodes.set(
      id,
      stepNodeOf(s.w, s.depth, superseded, runOfTrace.get(s.w.row.trace_id)),
    );
  }
  const stateNodes = [...graph.versions].map(([key, n]) => ({
    key,
    kind: n.kind,
    ref: n.ref,
    versionKey: n.versionKey,
    depth: n.depth,
  }));
  const nowStates = await artifactStatesAt(tx, chain, stateNodes, null, true);
  applyNowStates(draft, nowStates);
  if (startMatch === "ambiguous") markAmbiguousStarts(draft, starts.length);
  const read =
    direction === "forward"
      ? await readConsumers(tx, chain, graph.versions)
      : { items: [], cut: false };
  const consumed = [...read.items];
  hopsCut ||= read.cut;
  consumed.push(
    ...startConsumptions(graph.versions, resolved.itemTurn, startMatch),
  );
  addConsumptions(draft, consumed, direction);
  draft.edges = draft.edges.filter(
    (e) => draft.nodes.has(e.from) && draft.nodes.has(e.to),
  );
  const fresh =
    query.start === "item" && direction === "backward" && instrumented
      ? await chainFreshness(tx, chain, {
          steps: stepList,
          readAt: resolved.readAt,
          walkCut: depthReached || hopsCut,
          ambiguous: startMatch === "ambiguous",
          nodes: stateNodes,
        })
      : null;
  if (fresh !== null) applyAtRead(draft, fresh.atRead);
  groupSiblings(draft, query.expand ?? []);
  const grouped = draft.nodes.size;
  pruneToStart(draft);
  capNodes(draft, resolved.itemTurn?.id ?? null);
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
