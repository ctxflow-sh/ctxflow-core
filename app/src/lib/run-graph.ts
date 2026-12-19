/**
 * Projection of the step graph of a pipeline run (`PipelineRunGraph`) into what the canvas draws:
 * one node per step name (containers hold their child steps) and one edge per API edge, plus the
 * texts and the path helpers of the run page. `run-layout.ts` places the projection on the canvas.
 * Pure; the page owns the data and the state.
 */
import { countOf } from "@/lib/format";
import type { CanvasEdge, CanvasNode } from "@/lib/graph-canvas";
import type {
  AnalyticsArtifactCount as ArtifactCount,
  AnalyticsPipelineRunGraph as PipelineRunGraph,
  AnalyticsRunGraphEdge as RunGraphEdge,
  AnalyticsRunGraphNode as RunGraphNode,
} from "@/generated/api/types.gen";

/** Chips an expanded edge shows before its "more" chip. */
export const EXPAND_MAX = 8;

/** A step of the run: a card, or the box of a step that holds others. */
export interface RunStepNode extends CanvasNode {
  kind: "step";
  state: "ok" | "failed";
  step: RunGraphNode;
  /** It holds other steps. */
  container: boolean;
}

export interface RunEdge extends CanvasEdge {
  /** The edge of the API this one draws. */
  source: RunGraphEdge;
  /** A data edge to or from a container box, lighter than the others. */
  faint: boolean;
}

export interface RunModel {
  nodes: RunStepNode[];
  edges: RunEdge[];
  /** Data edges drawn (the ones a reader can open). */
  dataEdges: RunGraphEdge[];
}

/** The kind of an item as a reader sees it: the kind `""` is a plain value. */
export const kindName = (kind: string): string =>
  kind === "" ? "value" : kind;

/** `8 page` or `8 page · 2 manifest`. */
export function itemsLabel(items: readonly ArtifactCount[]): string {
  return items
    .filter((c) => c.count > 0)
    .map((c) => countOf(c.count, kindName(c.kind)))
    .join(" · ");
}

/** The version of an item as a reader sees it: its label, else its key without the internal prefix, cut short; `full` is the whole key for a tooltip. */
export function versionText(item: {
  versionLabel: string | null;
  versionKey: string;
}): { text: string; full: string } {
  if (item.versionLabel !== null && item.versionLabel !== "") {
    return { text: item.versionLabel, full: item.versionLabel };
  }
  if (item.versionKey === "") return { text: "no version", full: "" };
  const bare = item.versionKey.replace(/^[a-z0-9]{1,8}:/i, "");
  return {
    text: bare.length > 10 ? `${bare.slice(0, 10)}…` : bare,
    full: item.versionKey,
  };
}

/**
 * Cuts `text` to `max` characters in the middle, keeping the start and more of the end (the end of an
 * id or a URL tells two of them apart). `headShare` is the part of the kept text that is the start.
 */
export function middleEllipsis(
  text: string,
  max: number,
  headShare: number,
): string {
  if (text.length <= max) return text;
  const keep = Math.max(max - 1, 2);
  const head = Math.max(1, Math.round(keep * headShare));
  return `${text.slice(0, head)}…${text.slice(text.length - (keep - head))}`;
}

/** Items on an edge: all kinds together. */
export const edgeItemCount = (edge: RunGraphEdge): number =>
  edge.items.reduce((n, c) => n + c.count, 0);

/** Ids of the container nodes above each node, nearest first. */
function ancestorsOf(graph: PipelineRunGraph): Map<string, string[]> {
  const parent = new Map(graph.nodes.map((n) => [n.id, n.parent]));
  const up = new Map<string, string[]>();
  for (const n of graph.nodes) {
    const chain: string[] = [];
    for (
      let cur = parent.get(n.id) ?? null;
      cur !== null && !chain.includes(cur);
      cur = parent.get(cur) ?? null
    ) {
      chain.push(cur);
    }
    up.set(n.id, chain);
  }
  return up;
}

/**
 * The data edges to draw. A data edge with a container box at one end, when another data edge links the
 * same two steps through a step inside that box (`read-sitemap -> ingest-page` and `read-sitemap -> fetch-page`),
 * says nothing the inner edge does not: it is left out. The others are drawn, lighter.
 */
function visibleEdges(
  graph: PipelineRunGraph,
  up: ReadonlyMap<string, string[]>,
): { edge: RunGraphEdge; faint: boolean }[] {
  const within = (inner: string, outer: string): boolean =>
    inner === outer || (up.get(inner) ?? []).includes(outer);
  const data = graph.edges.filter((e) => e.kind === "data");
  return graph.edges.flatMap<{ edge: RunGraphEdge; faint: boolean }>((edge) => {
    if (!edge.container) return [{ edge, faint: false }];
    const shadowed = data.some(
      (o) =>
        o.id !== edge.id && within(o.from, edge.from) && within(o.to, edge.to),
    );
    return shadowed ? [] : [{ edge, faint: true }];
  });
}

function stepNodeOf(step: RunGraphNode, container: boolean): RunStepNode {
  const word = step.status === "failed" ? `${step.failed} failed` : "ok";
  return {
    id: step.id,
    kind: "step",
    state: step.status,
    title: `${step.name}: ${step.executions} ${step.executions === 1 ? "execution" : "executions"}, ${word}`,
    aria: `${step.name}, ${step.executions} ${step.executions === 1 ? "execution" : "executions"}, ${word}`,
    ref: null,
    step,
    container,
  };
}

/** The nodes and edges the canvas draws. */
export function projectRun(graph: PipelineRunGraph): RunModel {
  const up = ancestorsOf(graph);
  const holders = new Set(
    graph.nodes.flatMap((n) => (n.parent ? [n.parent] : [])),
  );
  const nodes = graph.nodes.map((n) => stepNodeOf(n, holders.has(n.id)));
  const edges: RunEdge[] = [];
  const dataEdges: RunGraphEdge[] = [];
  for (const { edge, faint } of visibleEdges(graph, up)) {
    const dotted = edge.kind === "order";
    if (!dotted) dataEdges.push(edge);
    edges.push({
      id: edge.id,
      from: edge.from,
      to: edge.to,
      label: dotted ? null : itemsLabel(edge.items),
      dotted,
      source: edge,
      faint,
    });
  }
  return { nodes, edges, dataEdges };
}

/**
 * The steps of an item's path in the order the data flows: along the edges of the path, and by first
 * execution where the edges do not decide (steps with no edge between them, or a cycle).
 */
export function pathOrder(
  graph: PipelineRunGraph,
  path: {
    nodes: readonly string[];
    edges: readonly string[];
    executions: readonly { node: string }[];
  },
): string[] {
  const nodes = [...new Set(path.nodes)];
  const present = new Set(nodes);
  const first = new Map<string, number>();
  path.executions.forEach((e, i) => {
    if (!first.has(e.node)) first.set(e.node, i);
  });
  const edgeById = new Map(graph.edges.map((e) => [e.id, e]));
  const after = new Map<string, string[]>();
  const waiting = new Map(nodes.map((n) => [n, 0]));
  for (const id of path.edges) {
    const e = edgeById.get(id);
    if (e === undefined || e.from === e.to) continue;
    if (!present.has(e.from) || !present.has(e.to)) continue;
    after.set(e.from, [...(after.get(e.from) ?? []), e.to]);
    waiting.set(e.to, (waiting.get(e.to) ?? 0) + 1);
  }
  const rank = (n: string): number => first.get(n) ?? Infinity;
  const byTime = (first: string, second: string): number =>
    rank(first) - rank(second) || first.localeCompare(second);
  const out: string[] = [];
  const left = new Set(nodes);
  while (left.size > 0) {
    const ready = [...left].filter((n) => (waiting.get(n) ?? 0) === 0);
    const next = [...(ready.length > 0 ? ready : left)].sort(byTime)[0];
    if (next === undefined) break;
    left.delete(next);
    out.push(next);
    for (const to of after.get(next) ?? []) {
      waiting.set(to, (waiting.get(to) ?? 1) - 1);
    }
  }
  return out;
}

/** What a selected item lights: nodes (with the boxes that hold them) and edges. */
export function highlightOf(
  graph: PipelineRunGraph,
  path: { nodes: readonly string[]; edges: readonly string[] },
): { nodes: Set<string>; edges: Set<string> } {
  const up = ancestorsOf(graph);
  const nodes = new Set<string>();
  for (const id of path.nodes) {
    nodes.add(id);
    for (const ancestor of up.get(id) ?? []) nodes.add(ancestor);
  }
  return { nodes, edges: new Set(path.edges) };
}
