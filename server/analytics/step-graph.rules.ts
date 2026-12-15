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
import { MAX_AGENT_HOPS } from "../trace/label";

/** A span as the parent walk reads it. */
export interface ParentSpan {
  parentSpanId: string | null;
  /** True when the span is a step (`step_name` is set). */
  isStep: boolean;
}

/**
 * The span id of the nearest ancestor of `spanId` that is a step, walking `parent_span_id` inside
 * one trace (non-step spans in between are skipped). Null when the walk reaches a span with no
 * parent, a parent that is not in the trace, or `MAX_AGENT_HOPS` hops, with no step on the way.
 */
export function stepAncestorOf(
  spanId: string,
  spans: ReadonlyMap<string, ParentSpan>,
): string | null {
  let id = spans.get(spanId)?.parentSpanId ?? null;
  for (let hop = 0; hop < MAX_AGENT_HOPS && id !== null; hop++) {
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

/** One execution of a step, with what it takes and outputs (a failed writer outputs nothing). */
export interface GraphStep {
  traceId: string;
  spanId: string;
  name: string;
  /** `span_id` of the step this one runs in (same trace); null at the top. */
  parentSpanId: string | null;
  failed: boolean;
  superseded: boolean;
  /** Start as stored text (microseconds): the order key; null with no start. */
  startedText: string | null;
  startedIso: string | null;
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

/** What an execution derives: each input item and the output items it reaches. */
interface ExecLinks {
  /** Input items that reach no output. */
  dead: ModelItem[];
  links: { input: ModelItem; output: ModelItem }[];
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
  links: ExecLinks[];
}

const SEP = "\0";
const artifactKeyOf = (m: { kind: string; ref: string }): string =>
  `${m.kind}${SEP}${m.ref}`;
const mentionKeyOf = (m: Mention): string =>
  `${artifactKeyOf(m)}${SEP}${m.versionKey}`;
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

/** The outputs an input reaches in one execution: those a pair derives from it, and those no pair derives. */
function reachedOutputs(s: GraphStep, input: Mention): Mention[] {
  const key = mentionKeyOf(input);
  return s.outputs.filter(
    (o) =>
      s.pairs.some(
        (p) =>
          mentionKeyOf(p.input) === key &&
          mentionKeyOf(p.output) === mentionKeyOf(o),
      ) || !s.pairs.some((p) => mentionKeyOf(p.output) === mentionKeyOf(o)),
  );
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

/** Nodes (one per step name), the parent of each and its figures. */
function buildNodes(steps: readonly GraphStep[]): RunGraphNode[] {
  // Earliest start first, so "first" in every tie is the earliest.
  const order = steps
    .map((s, index) => ({ s, index }))
    .sort(
      (a, b) =>
        compare(a.s.startedText ?? "￿", b.s.startedText ?? "￿") ||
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
  for (const [name, list] of byName) {
    const parents = list.flatMap((s) => {
      const p =
        s.parentSpanId === null
          ? undefined
          : nameOfSpan.get(`${s.traceId}/${s.parentSpanId}`);
      return p === undefined || p === name ? [] : [p];
    });
    const failed = list.filter((s) => s.failed && !s.superseded).length;
    const ends = list.flatMap((s) => (s.endedIso === null ? [] : [s.endedIso]));
    nodes.push({
      id: name,
      name,
      parent: mostCommon(parents),
      executions: list.length,
      failed,
      status: failed > 0 ? "failed" : "ok",
      startedAt: list.find((s) => s.startedIso !== null)?.startedIso ?? "",
      endedAt: ends.length === 0 ? null : ends.sort(compare).at(-1)!,
      serviceName: mostCommon(
        list.flatMap((s) => (s.serviceName === null ? [] : [s.serviceName])),
      ),
    });
  }
  return breakParentCycles(nodes);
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

/** Data edges: the items of the run, from the nodes that output them to the nodes that take them. */
function buildDataEdges(
  items: Iterable<ModelItem>,
  nodeOf: readonly string[],
): { edges: RunGraphEdge[]; edgeItems: Map<string, Set<string>> } {
  const found = new Map<
    string,
    { from: string; to: string; items: ModelItem[] }
  >();
  for (const item of items) {
    const pairs = new Set<string>();
    for (const p of item.producers) {
      for (const c of item.consumers)
        pairs.add(`${nodeOf[p]}${SEP}${nodeOf[c]}`);
    }
    for (const pair of pairs) {
      const [from = "", to = ""] = pair.split(SEP);
      const edge = found.get(pair) ?? { from, to, items: [] };
      edge.items.push(item);
      found.set(pair, edge);
    }
  }
  const edgeItems = new Map<string, Set<string>>();
  const edges = [...found.values()]
    .sort((a, b) => compare(a.from, b.from) || compare(a.to, b.to))
    .map((e): RunGraphEdge => {
      const id = `data:${e.from}>${e.to}`;
      edgeItems.set(id, new Set(e.items.map((i) => i.key)));
      return {
        id,
        from: e.from,
        to: e.to,
        kind: "data",
        items: countKinds(e.items),
      };
    });
  return { edges, edgeItems };
}

/** Order edges: each sibling to the next one (by first start) when no data edge links the two. */
function buildOrderEdges(
  nodes: readonly RunGraphNode[],
  data: readonly RunGraphEdge[],
): RunGraphEdge[] {
  const linked = new Set(data.flatMap((e) => [`${e.from}${SEP}${e.to}`]));
  const siblings = new Map<string, RunGraphNode[]>();
  for (const n of nodes) {
    const key = n.parent ?? "";
    siblings.set(key, [...(siblings.get(key) ?? []), n]);
  }
  const out: RunGraphEdge[] = [];
  for (const group of siblings.values()) {
    const sorted = [...group].sort(
      (a, b) =>
        compare(a.startedAt || "￿", b.startedAt || "￿") ||
        // Same start (a 0 ms step and the next one): the one that ends first runs first.
        compare(a.endedAt ?? "￿", b.endedAt ?? "￿") ||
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
        id: `order:${a.id}>${b.id}`,
        from: a.id,
        to: b.id,
        kind: "order",
        items: [],
      });
    }
  }
  return out.sort((a, b) => compare(a.id, b.id));
}

/** Everything the three reads of a run need, built once from its executions. */
export function buildRunModel(steps: readonly GraphStep[]): RunModel {
  const nodes = buildNodes(steps);
  const nodeOf = steps.map((s) => s.name);
  const { items, resolve } = buildItems(steps);
  const links: ExecLinks[] = steps.map((s, index) => {
    const out: ExecLinks = { dead: [], links: [] };
    for (const m of s.outputs) {
      for (const o of resolve(m)) o.producers.add(index);
    }
    for (const m of s.inputs) {
      const reached = reachedOutputs(s, m).flatMap(resolve);
      for (const input of resolve(m)) {
        input.consumers.add(index);
        if (reached.length === 0) out.dead.push(input);
        for (const output of reached) out.links.push({ input, output });
      }
    }
    return out;
  });
  const { edges: data, edgeItems } = buildDataEdges(items.values(), nodeOf);
  const dataEdge = new Map(data.map((e) => [`${e.from}${SEP}${e.to}`, e.id]));
  return {
    graph: { nodes, edges: [...data, ...buildOrderEdges(nodes, data)] },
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
    links,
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
export interface ItemsFilter {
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
export type ItemPath = Omit<RunItemPath, "executions"> & {
  executions: { node: string; traceId: string; spanId: string }[];
};

/** The identity of the item a path starts at; `version` null stands for every version. */
export interface PathStart {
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

/** The inputs that feed `item`, from the executions that output it. */
function feeding(model: RunModel, st: PathState, item: ModelItem): ModelItem[] {
  const next: ModelItem[] = [];
  for (const e of item.producers) {
    st.execs.add(e);
    for (const l of model.links[e]!.links) {
      if (l.output === item) next.push(l.input);
    }
  }
  return next;
}

/** The outputs the executions that take `item` derive from it; where it gets no further the path ends. */
function derived(model: RunModel, st: PathState, item: ModelItem): ModelItem[] {
  const next: ModelItem[] = [];
  for (const e of item.consumers) {
    st.execs.add(e);
    const reached = model.links[e]!.links.filter((l) => l.input === item);
    next.push(...reached.map((l) => l.output));
    if (reached.length === 0) addEnd(model, st, e, item.kind);
  }
  if (item.consumers.size === 0) {
    for (const e of item.producers) addEnd(model, st, e, item.kind);
  }
  return next;
}

/** One direction of the closure from `starts`, bounded by `cap` items. */
function walkPath(
  model: RunModel,
  st: PathState,
  starts: readonly ModelItem[],
  forward: boolean,
  cap: number,
): void {
  const seen = new Set(starts.map((i) => i.key));
  const queue = [...starts];
  while (queue.length > 0) {
    const item = queue.shift()!;
    if (st.items.size >= cap && !st.items.has(item.key)) {
      st.truncated = true;
      continue;
    }
    st.items.set(item.key, item);
    for (const n of forward
      ? derived(model, st, item)
      : feeding(model, st, item)) {
      if (seen.has(n.key)) continue;
      seen.add(n.key);
      queue.push(n);
    }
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
          model.steps[a]!.startedText ?? "\uffff",
          model.steps[b]!.startedText ?? "\uffff",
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
