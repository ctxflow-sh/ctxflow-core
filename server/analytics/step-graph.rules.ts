/**
 * The step graph of one pipeline run, from the steps and artifacts the repo already loaded: one node
 * per step name, `data` edges where an item flows from one name to another, `order` edges between
 * siblings with no data between them, the items of the run and the path of one item. Pure: no
 * clock, no SQL. "The same item" is the rule of the provenance walk: the same kind and ref, and the
 * same version key, where `''` (a version that cannot be told apart) stands for every version.
 */
import type {
  ArtifactCount,
  PipelineRunGraph,
  RunGraphEdge,
  RunGraphNode,
  RunItem,
  RunItemPath,
} from "#shared/pipelines";
import { displayName } from "#shared/display-name";
import {
  KEY_SEP as SEP,
  artifactKeyOf,
  itemKeyOf,
} from "./item-identity.rules";

/** Most parent hops the walk from a span to its step takes. */
const MAX_PARENT_HOPS = 32;

/** A span as the parent walk reads it. */
export interface ParentSpan {
  parentSpanId: string | null;
  /** True when the span is a step (`step_name` is set). */
  isStep: boolean;
}

/**
 * The span id of the nearest ancestor of `spanId` that is a step, walking `parent_span_id` inside
 * one trace (non-step spans in between are skipped). Null when the walk reaches a span with no
 * parent, a parent that is not in the trace, or `MAX_PARENT_HOPS` hops, with no step on the way.
 */
export function stepAncestorOf(
  spanId: string,
  spans: ReadonlyMap<string, ParentSpan>,
): string | null {
  let id = spans.get(spanId)?.parentSpanId ?? null;
  for (let hop = 0; hop < MAX_PARENT_HOPS && id !== null; hop++) {
    const parent = spans.get(id);
    if (parent === undefined) return null;
    if (parent.isStep) return id;
    id = parent.parentSpanId;
  }
  return null;
}

/** An artifact version a step names. */
export interface Mention {
  kind: string;
  ref: string;
  versionKey: string;
  versionLabel: string | null;
}

/**
 * One execution of a step, with what it takes and outputs (a failed writer outputs nothing). A
 * `writer` is a lineage span that is not a step (`data.write`): it makes no node and `name` is
 * the step it runs in, whose node gets what it outputs.
 */
export interface GraphStep {
  traceId: string;
  spanId: string;
  name: string;
  /** `span_id` of the step this one runs in (same trace); null at the top. */
  parentSpanId: string | null;
  writer: boolean;
  failed: boolean;
  superseded: boolean;
  /** Start as stored text (microseconds): the order key; null with no start. */
  startedText: string | null;
  startedIso: string | null;
  endedText: string | null;
  endedIso: string | null;
  serviceName: string | null;
  inputs: Mention[];
  outputs: Mention[];
  /** Explicit or positional derivations: the output derives from the input. */
  pairs: { input: Mention; output: Mention }[];
}

/** An item of the run: one artifact version, with the executions that output and take it. */
interface ModelItem {
  key: string;
  kind: string;
  ref: string;
  versionKey: string;
  versionLabel: string | null;
  producers: Set<number>;
  consumers: Set<number>;
}

/**
 * What one execution derives, without the product of its inputs and outputs: the outputs each input
 * is paired with, the inputs that feed each paired output, and the outputs no pair names (every
 * input reaches them).
 */
interface ExecLinks {
  inputs: ModelItem[];
  reaches: Map<ModelItem, ModelItem[]>;
  fedBy: Map<ModelItem, ModelItem[]>;
  free: ModelItem[];
  freeSet: Set<ModelItem>;
}

/** The graph and everything the reads of one run share. */
export interface RunModel {
  graph: Omit<PipelineRunGraph, "truncated">;
  items: ModelItem[];
  steps: readonly GraphStep[];
  /** Node id of each execution (index of `steps`). */
  nodeOf: string[];
  /** Item keys that flow on each data edge, by edge id. */
  edgeItems: ReadonlyMap<string, ReadonlySet<string>>;
  /** Data edge id by `from` and `to` node. */
  dataEdge: ReadonlyMap<string, string>;
  /** What execution `e` derives; built on first use (only the path read needs it). */
  links: (e: number) => ExecLinks;
}

/** Sorts after any time text. */
const NONE = "\uffff";

function compare(a: string, b: string): number {
  if (a === b) return 0;
  return a < b ? -1 : 1;
}

/** Counts of items by kind, sorted by kind. */
function countKinds(items: Iterable<{ kind: string }>): ArtifactCount[] {
  const by = new Map<string, number>();
  for (const i of items) by.set(i.kind, (by.get(i.kind) ?? 0) + 1);
  return [...by.entries()]
    .sort(([a], [b]) => compare(a, b))
    .map(([kind, count]) => ({ kind, count }));
}

/** The items of the run: a mention with no version stands for every named version of its artifact. */
function buildItems(steps: readonly GraphStep[]): {
  items: Map<string, ModelItem>;
  resolve: (m: Mention) => ModelItem[];
} {
  const specific = new Map<string, Map<string, string | null>>();
  const mentions = steps.flatMap((s) => [...s.inputs, ...s.outputs]);
  for (const m of mentions) {
    if (m.versionKey === "") continue;
    const versions = specific.get(artifactKeyOf(m)) ?? new Map();
    if (versions.get(m.versionKey) == null) {
      versions.set(m.versionKey, m.versionLabel);
    }
    specific.set(artifactKeyOf(m), versions);
  }
  const items = new Map<string, ModelItem>();
  const itemOf = (m: Mention, versionKey: string): ModelItem => {
    const key = `${artifactKeyOf(m)}${SEP}${versionKey}`;
    const known = items.get(key);
    if (known !== undefined) return known;
    const made: ModelItem = {
      key,
      kind: m.kind,
      ref: m.ref,
      versionKey,
      versionLabel:
        versionKey === ""
          ? null
          : (specific.get(artifactKeyOf(m))?.get(versionKey) ?? null),
      producers: new Set(),
      consumers: new Set(),
    };
    items.set(key, made);
    return made;
  };
  const resolve = (m: Mention): ModelItem[] => {
    const versions = specific.get(artifactKeyOf(m));
    if (m.versionKey === "" && versions !== undefined) {
      return [...versions.keys()].sort(compare).map((v) => itemOf(m, v));
    }
    return [itemOf(m, m.versionKey)];
  };
  return { items, resolve };
}

/** The links of one execution, in time linear in its inputs, outputs and pairs. */
function execLinksOf(
  s: GraphStep,
  resolve: (m: Mention) => ModelItem[],
): ExecLinks {
  const links: ExecLinks = {
    inputs: s.inputs.flatMap(resolve),
    reaches: new Map(),
    fedBy: new Map(),
    free: [],
    freeSet: new Set(),
  };
  const add = (
    map: Map<ModelItem, ModelItem[]>,
    k: ModelItem,
    v: ModelItem,
  ): void => {
    const list = map.get(k);
    if (list === undefined) map.set(k, [v]);
    else list.push(v);
  };
  const paired = new Set<string>();
  for (const p of s.pairs) {
    paired.add(itemKeyOf(p.output));
    for (const input of resolve(p.input)) {
      for (const output of resolve(p.output)) {
        add(links.reaches, input, output);
        add(links.fedBy, output, input);
      }
    }
  }
  for (const m of s.outputs) {
    if (paired.has(itemKeyOf(m))) continue;
    for (const o of resolve(m)) {
      links.free.push(o);
      links.freeSet.add(o);
    }
  }
  return links;
}

/** The most common value; a tie goes to the one that comes first in `values` order. */
function mostCommon(values: readonly string[]): string | null {
  const count = new Map<string, number>();
  for (const v of values) count.set(v, (count.get(v) ?? 0) + 1);
  let best: string | null = null;
  for (const [v, n] of count) {
    if (best === null || n > (count.get(best) ?? 0)) best = v;
  }
  return best;
}

/** The start and end (as stored, microseconds) of the first execution of a node: the key that orders siblings. */
type FirstRun = ReadonlyMap<string, { start: string; end: string }>;

/** Nodes (one per step name, writers left out), the parent of each and its figures. */
function buildNodes(allSteps: readonly GraphStep[]): {
  nodes: RunGraphNode[];
  first: FirstRun;
} {
  const steps = allSteps.filter((s) => !s.writer);
  // Earliest start first, so "first" in every tie is the earliest.
  const order = steps
    .map((s, index) => ({ s, index }))
    .sort(
      (a, b) =>
        compare(a.s.startedText ?? NONE, b.s.startedText ?? NONE) ||
        a.index - b.index,
    );
  const nameOfSpan = new Map(
    steps.map((s) => [`${s.traceId}/${s.spanId}`, s.name]),
  );
  const byName = new Map<string, GraphStep[]>();
  for (const { s } of order) {
    byName.set(s.name, [...(byName.get(s.name) ?? []), s]);
  }
  const nodes: RunGraphNode[] = [];
  const first = new Map<string, { start: string; end: string }>();
  for (const [name, list] of byName) {
    first.set(name, {
      start: list[0]!.startedText ?? NONE,
      end: list[0]!.endedText ?? NONE,
    });
    const parents = list.flatMap((s) => {
      const p =
        s.parentSpanId === null
          ? undefined
          : nameOfSpan.get(`${s.traceId}/${s.parentSpanId}`);
      return p === undefined || p === name ? [] : [p];
    });
    const failed = list.filter((s) => s.failed && !s.superseded).length;
    const retried = list.filter((s) => s.failed && s.superseded).length;
    const ends = list.flatMap((s) => (s.endedIso === null ? [] : [s.endedIso]));
    nodes.push({
      id: name,
      name,
      parent: mostCommon(parents),
      executions: list.length,
      failed,
      retried,
      status: failed > 0 ? "failed" : "ok",
      startedAt: list.find((s) => s.startedIso !== null)?.startedIso ?? "",
      endedAt: ends.length === 0 ? null : ends.sort(compare).at(-1)!,
      serviceName: mostCommon(
        list.flatMap((s) => (s.serviceName === null ? [] : [s.serviceName])),
      ),
    });
  }
  return { nodes: breakParentCycles(nodes), first };
}

/** A parent chain that loops (names that nest each other) is cut at the node where the walk started. */
function breakParentCycles(nodes: RunGraphNode[]): RunGraphNode[] {
  const parentOf = new Map(nodes.map((n) => [n.id, n.parent]));
  for (const n of nodes) {
    const seen = new Set([n.id]);
    let up = parentOf.get(n.id) ?? null;
    while (up !== null && !seen.has(up)) {
      seen.add(up);
      up = parentOf.get(up) ?? null;
    }
    if (up !== null) parentOf.set(n.id, null);
  }
  return nodes.map((n) => ({ ...n, parent: parentOf.get(n.id) ?? null }));
}

/** The id of an edge: unambiguous whatever the characters of the step names, opaque to the client. */
const edgeId = (kind: "data" | "order", from: string, to: string): string =>
  `${kind}:${encodeURIComponent(from)}>${encodeURIComponent(to)}`;

/** Distinct node ids of a set of executions. */
const nodeSet = (nodeOf: readonly string[], execs: Set<number>): Set<string> =>
  new Set([...execs].map((e) => nodeOf[e]!));

/**
 * Data edges: for each item, from the nodes that output it to the nodes that take it. A node has no
 * edge to itself. `container` marks an edge with a node that holds other nodes at one end.
 */
function buildDataEdges(
  items: Iterable<ModelItem>,
  nodeOf: readonly string[],
  containers: ReadonlySet<string>,
): { edges: RunGraphEdge[]; edgeItems: Map<string, Set<string>> } {
  const found = new Map<
    string,
    { from: string; to: string; items: ModelItem[] }
  >();
  for (const item of items) {
    const to = nodeSet(nodeOf, item.consumers);
    for (const from of nodeSet(nodeOf, item.producers)) {
      for (const target of to) {
        if (from === target) continue;
        const key = `${from}${SEP}${target}`;
        const edge = found.get(key) ?? { from, to: target, items: [] };
        edge.items.push(item);
        found.set(key, edge);
      }
    }
  }
  const edgeItems = new Map<string, Set<string>>();
  const edges = [...found.values()]
    .sort((a, b) => compare(a.from, b.from) || compare(a.to, b.to))
    .map((e): RunGraphEdge => {
      const id = edgeId("data", e.from, e.to);
      edgeItems.set(id, new Set(e.items.map((i) => i.key)));
      return {
        id,
        from: e.from,
        to: e.to,
        kind: "data",
        items: countKinds(e.items),
        container: containers.has(e.from) || containers.has(e.to),
      };
    });
  return { edges, edgeItems };
}

/** Order edges: each sibling to the next one (by first execution) when no data edge links the two. */
function buildOrderEdges(
  nodes: readonly RunGraphNode[],
  data: readonly RunGraphEdge[],
  first: FirstRun,
): RunGraphEdge[] {
  const linked = new Set(data.map((e) => `${e.from}${SEP}${e.to}`));
  const siblings = new Map<string, RunGraphNode[]>();
  for (const n of nodes) {
    const key = n.parent ?? "";
    siblings.set(key, [...(siblings.get(key) ?? []), n]);
  }
  const startOf = (n: RunGraphNode) => first.get(n.id)?.start ?? NONE;
  const endOf = (n: RunGraphNode) => first.get(n.id)?.end ?? NONE;
  const out: RunGraphEdge[] = [];
  for (const group of siblings.values()) {
    // The start of the first execution, then its end (a 0 ms step that starts with the next one), then the name.
    const sorted = [...group].sort(
      (a, b) =>
        compare(startOf(a), startOf(b)) ||
        compare(endOf(a), endOf(b)) ||
        compare(a.name, b.name),
    );
    for (let i = 0; i + 1 < sorted.length; i++) {
      const a = sorted[i]!;
      const b = sorted[i + 1]!;
      if (
        linked.has(`${a.id}${SEP}${b.id}`) ||
        linked.has(`${b.id}${SEP}${a.id}`)
      ) {
        continue;
      }
      out.push({
        id: edgeId("order", a.id, b.id),
        from: a.id,
        to: b.id,
        kind: "order",
        items: [],
        container: false,
      });
    }
  }
  return out.sort((a, b) => compare(a.id, b.id));
}

/** Everything the three reads of a run need, built once from its executions. */
export function buildRunModel(steps: readonly GraphStep[]): RunModel {
  const { nodes, first } = buildNodes(steps);
  const nodeOf = steps.map((s) => s.name);
  const { items, resolve } = buildItems(steps);
  steps.forEach((s, index) => {
    for (const m of s.outputs) {
      for (const o of resolve(m)) o.producers.add(index);
    }
    for (const m of s.inputs) {
      for (const i of resolve(m)) i.consumers.add(index);
    }
  });
  const containers = new Set(
    nodes.flatMap((n) => (n.parent === null ? [] : [n.parent])),
  );
  const { edges: data, edgeItems } = buildDataEdges(
    items.values(),
    nodeOf,
    containers,
  );
  const dataEdge = new Map(data.map((e) => [`${e.from}${SEP}${e.to}`, e.id]));
  const memo = new Map<number, ExecLinks>();
  return {
    graph: { nodes, edges: [...data, ...buildOrderEdges(nodes, data, first)] },
    items: [...items.values()].sort(
      (a, b) =>
        compare(a.kind, b.kind) ||
        compare(a.ref, b.ref) ||
        compare(a.versionKey, b.versionKey),
    ),
    steps,
    nodeOf,
    edgeItems,
    dataEdge,
    links: (e) => {
      const known = memo.get(e) ?? execLinksOf(steps[e]!, resolve);
      memo.set(e, known);
      return known;
    },
  };
}

/** Node ids of a set of executions, sorted. */
const nodesOf = (model: RunModel, execs: Iterable<number>): string[] =>
  [...new Set([...execs].map((e) => model.nodeOf[e]!))].sort(compare);

/** An item as the contract shows it. */
function itemView(model: RunModel, i: ModelItem): RunItem {
  let plain: "value" | "value_hash" | null = null;
  if (i.kind === "")
    plain = i.versionKey === `h:${i.ref}` ? "value_hash" : "value";
  return {
    kind: i.kind,
    ref: i.ref,
    versionKey: i.versionKey,
    versionLabel: i.versionLabel,
    name: displayName({
      kind: "artifact",
      artifactKind: i.kind,
      ref: i.ref,
      plain,
    }).label,
    producedBy: nodesOf(model, i.producers),
    consumedBy: nodesOf(model, i.consumers),
  };
}

/** The kinds of the items of the whole run. */
export function runKinds(model: RunModel): ArtifactCount[] {
  return countKinds(model.items);
}

/** Filters of a page of items. */
interface ItemsFilter {
  kind?: string;
  /** Edge id: only the items that flow on it. */
  edge?: string;
  /** Node id: only the items that step names. */
  step?: string;
  /** Position after which the page starts: kind, ref and version key of the last item before it. */
  after: [string, string, string] | null;
  limit: number;
}

/** A page of items in the order kind, ref, version key; `next` is the position after its last item when more follow. */
export function itemsPage(
  model: RunModel,
  f: ItemsFilter,
): { items: RunItem[]; next: [string, string, string] | null } {
  const onEdge =
    f.edge === undefined ? null : (model.edgeItems.get(f.edge) ?? new Set());
  const atStep = (execs: Set<number>): boolean =>
    [...execs].some((e) => model.nodeOf[e] === f.step);
  const keep = model.items.filter((i) => {
    if (f.kind !== undefined && i.kind !== f.kind) return false;
    if (onEdge !== null && !onEdge.has(i.key)) return false;
    if (f.step !== undefined && !atStep(i.producers) && !atStep(i.consumers)) {
      return false;
    }
    return f.after === null || compareItem(i, f.after) > 0;
  });
  const page = keep.slice(0, f.limit);
  const last = page.at(-1);
  return {
    items: page.map((i) => itemView(model, i)),
    next:
      last !== undefined && keep.length > f.limit
        ? [last.kind, last.ref, last.versionKey]
        : null,
  };
}

/** Order of two items by kind, ref and version key; `b` is a position. */
function compareItem(
  a: { kind: string; ref: string; versionKey: string },
  b: readonly [string, string, string],
): number {
  return (
    compare(a.kind, b[0]) || compare(a.ref, b[1]) || compare(a.versionKey, b[2])
  );
}

/** An item path before the repo adds the span link of each execution. */
type ItemPath = Omit<RunItemPath, "executions"> & {
  executions: { node: string; traceId: string; spanId: string }[];
};

/** The identity of the item a path starts at; `version` null stands for every version. */
interface PathStart {
  kind: string;
  ref: string;
  version: string | null;
}

/** What a walk of the path collects. */
interface PathState {
  items: Map<string, ModelItem>;
  execs: Set<number>;
  ends: Map<string, { node: string; kind: string }>;
  truncated: boolean;
}

/** Marks the node of execution `e` as a place where the path stops for an item of `kind`. */
function addEnd(model: RunModel, st: PathState, e: number, kind: string): void {
  const node = model.nodeOf[e]!;
  st.ends.set(`${node}${SEP}${kind}`, { node, kind });
}

/** Receives each item a step of the walk reaches. */
type Reach = (item: ModelItem) => void;

/** The inputs that feed `item`, from the executions that output it: those a pair names, or every input of an execution no pair names it in. */
function feeding(
  model: RunModel,
  st: PathState,
  item: ModelItem,
  reach: Reach,
): void {
  for (const e of item.producers) {
    st.execs.add(e);
    const l = model.links(e);
    for (const i of l.fedBy.get(item) ?? []) reach(i);
    if (l.freeSet.has(item)) for (const i of l.inputs) reach(i);
  }
}

/** The outputs the executions that take `item` derive from it; where it gets no further the path ends. */
function derived(
  model: RunModel,
  st: PathState,
  item: ModelItem,
  reach: Reach,
): void {
  for (const e of item.consumers) {
    st.execs.add(e);
    const l = model.links(e);
    const paired = l.reaches.get(item) ?? [];
    for (const o of paired) reach(o);
    for (const o of l.free) reach(o);
    if (paired.length === 0 && l.free.length === 0) {
      addEnd(model, st, e, item.kind);
    }
  }
  if (item.consumers.size === 0) {
    for (const e of item.producers) addEnd(model, st, e, item.kind);
  }
}

/** One direction of the closure from `starts`, bounded by `cap` items: nothing is queued past it. */
function walkPath(
  model: RunModel,
  st: PathState,
  starts: readonly ModelItem[],
  forward: boolean,
  cap: number,
): void {
  const seen = new Set(starts.map((i) => i.key));
  // The keys that count against the cap: what the path holds and what this walk queued.
  const admitted = new Set([...st.items.keys(), ...seen]);
  const queue = [...starts];
  let head = 0;
  const reach: Reach = (n) => {
    if (seen.has(n.key)) return;
    if (admitted.size >= cap && !admitted.has(n.key)) {
      st.truncated = true;
      return;
    }
    seen.add(n.key);
    admitted.add(n.key);
    queue.push(n);
  };
  for (; head < queue.length; head++) {
    const item = queue[head]!;
    st.items.set(item.key, item);
    if (forward) derived(model, st, item, reach);
    else feeding(model, st, item, reach);
  }
}

/** The data edges between executions of the path that carry an item of the path. */
function pathEdges(model: RunModel, st: PathState): string[] {
  const edges = new Set<string>();
  for (const i of st.items.values()) {
    for (const p of i.producers) {
      for (const c of i.consumers) {
        if (!st.execs.has(p) || !st.execs.has(c)) continue;
        const id = model.dataEdge.get(
          `${model.nodeOf[p]}${SEP}${model.nodeOf[c]}`,
        );
        if (id !== undefined) edges.add(id);
      }
    }
  }
  return [...edges].sort(compare);
}

/**
 * The lineage of an item inside the run: forward through the executions that take it and the items
 * they reach, backward through the executions that output it and the inputs that feed them. Null
 * when the run has no such item. The closure stops at `cap` items (`truncated`).
 */
export function itemPath(
  model: RunModel,
  start: PathStart,
  cap: number,
): ItemPath | null {
  const starts = model.items.filter(
    (i) =>
      i.kind === start.kind &&
      i.ref === start.ref &&
      (start.version === null || i.versionKey === start.version),
  );
  if (starts.length === 0) return null;
  const st: PathState = {
    items: new Map(),
    execs: new Set(),
    ends: new Map(),
    truncated: false,
  };
  walkPath(model, st, starts, true, cap);
  walkPath(model, st, starts, false, cap);
  const pathItems = [...st.items.values()].sort((a, b) =>
    compareItem(a, [b.kind, b.ref, b.versionKey]),
  );
  const executions = [...st.execs]
    .sort(
      (a, b) =>
        compare(
          model.steps[a]!.startedText ?? NONE,
          model.steps[b]!.startedText ?? NONE,
        ) || a - b,
    )
    .map((e) => ({
      node: model.nodeOf[e]!,
      traceId: model.steps[e]!.traceId,
      spanId: model.steps[e]!.spanId,
    }));
  return {
    nodes: nodesOf(model, st.execs),
    edges: pathEdges(model, st),
    items: pathItems.map((i) => itemView(model, i)),
    executions,
    ends: [...st.ends.values()].sort(
      (x, y) => compare(x.node, y.node) || compare(x.kind, y.kind),
    ),
    truncated: st.truncated,
  };
}
