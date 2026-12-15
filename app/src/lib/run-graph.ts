/**
 * Projection of the step graph of a pipeline run (`PipelineRunGraph`) into what the canvas draws:
 * one node per step name (containers hold their child steps), one edge per API edge, and an
 * optional strip of item chips that opens on a data edge. Laid out left to right by `autoLayout`
 * (top to bottom on a phone). Pure; the page owns the data and the state.
 */
import type {
  ArtifactCount,
  PipelineRunGraph,
  RunGraphEdge,
  RunGraphNode,
} from "#shared/pipelines";
import { autoLayout, type LayoutBox, type LayoutNode } from "@/lib/auto-layout";
import type {
  CanvasEdge,
  CanvasLayout,
  CanvasNode,
  Orientation,
  PlacedEdge,
  PlacedNode,
} from "@/lib/graph-canvas";

/** Size of a step card. */
const STEP_W = 152;
const STEP_H = 56;
/** Chips an expanded edge shows before its "more" chip. */
export const EXPAND_MAX = 8;
/** Size of the strip of chips: two columns, a caption row and one row per two chips. */
const STRIP_W = 292;
const STRIP_CAPTION = 30;
const STRIP_ROW = 30;
const STRIP_PAD = 16;
const NODE_GAP = 24;
const RANK_GAP = 78;

/** A step of the run: a card, or the box of a step that holds others. */
export interface RunStepNode extends CanvasNode {
  kind: "step";
  state: "ok" | "failed";
  step: RunGraphNode;
  /** It holds other steps. */
  container: boolean;
}

/** The chips of an expanded data edge, laid out as a node between the two ends. */
export interface RunStripNode extends CanvasNode {
  kind: "strip";
  state: "strip";
  edge: RunGraphEdge;
  /** Chips the strip has room for, and items of the edge it does not show. */
  shown: number;
  more: number;
}

export type RunNode = RunStepNode | RunStripNode;

export interface RunEdge extends CanvasEdge {
  /** The edge of the API this one draws (an expanded edge is drawn as two halves). */
  source: RunGraphEdge;
  /** A data edge to or from a container box, lighter than the others. */
  faint: boolean;
}

export interface RunModel {
  nodes: RunNode[];
  edges: RunEdge[];
  /** Data edges drawn (the ones a reader can open). */
  dataEdges: RunGraphEdge[];
  /** The graph holds no data edge at all: the steps declared no inputs or outputs. */
  orderOnly: boolean;
}

/** `8 page` or `8 page · 2 manifest`; the kind `""` is a plain value. */
export function itemsLabel(items: readonly ArtifactCount[]): string {
  return items
    .filter((c) => c.count > 0)
    .map((c) => `${c.count} ${c.kind === "" ? "value" : c.kind}`)
    .join(" · ");
}

/** Items on an edge: all kinds together. */
export const edgeItemCount = (edge: RunGraphEdge): number =>
  edge.items.reduce((n, c) => n + c.count, 0);

/** Id of the strip node of an edge. */
const stripId = (edgeId: string): string => `strip:${edgeId}`;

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

/** Chips an expanded edge has room for. */
function chipCount(edge: RunGraphEdge): number {
  return Math.min(EXPAND_MAX, edgeItemCount(edge));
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

/** The nodes and edges the canvas draws; `expanded` is the id of the data edge opened to its chips, if it is drawn. */
export function projectRun(
  graph: PipelineRunGraph,
  expanded: string | null,
): RunModel {
  const up = ancestorsOf(graph);
  const holders = new Set(
    graph.nodes.flatMap((n) => (n.parent ? [n.parent] : [])),
  );
  const nodes: RunNode[] = graph.nodes.map((n) =>
    stepNodeOf(n, holders.has(n.id)),
  );
  const edges: RunEdge[] = [];
  const dataEdges: RunGraphEdge[] = [];
  for (const { edge, faint } of visibleEdges(graph, up)) {
    const dotted = edge.kind === "order";
    const label = dotted ? null : itemsLabel(edge.items);
    if (!dotted) dataEdges.push(edge);
    if (edge.id !== expanded || dotted) {
      edges.push({
        id: edge.id,
        from: edge.from,
        to: edge.to,
        label,
        dotted,
        source: edge,
        faint,
      });
      continue;
    }
    const id = stripId(edge.id);
    const shown = chipCount(edge);
    nodes.push({
      id,
      kind: "strip",
      state: "strip",
      title: `Items on the edge ${edge.from} to ${edge.to}`,
      aria: `Items that flow from ${edge.from} to ${edge.to}`,
      ref: null,
      edge,
      shown,
      more: Math.max(0, edgeItemCount(edge) - shown),
    });
    edges.push(
      {
        id: `${edge.id}#in`,
        from: edge.from,
        to: id,
        label,
        dotted: false,
        source: edge,
        faint: false,
      },
      {
        id: `${edge.id}#out`,
        from: id,
        to: edge.to,
        label: null,
        dotted: false,
        source: edge,
        faint: false,
      },
    );
  }
  return {
    nodes,
    edges,
    dataEdges,
    orderOnly: !graph.edges.some((e) => e.kind === "data"),
  };
}

/** Height of the strip of an edge that shows `shown` chips (and a "more" chip when `more`). */
function stripHeight(n: RunStripNode): number {
  const chips = n.shown + (n.more > 0 ? 1 : 0);
  return STRIP_CAPTION + Math.ceil(chips / 2) * STRIP_ROW + STRIP_PAD;
}

/** The container the strip of `edge` sits in: the deepest one that holds both ends. */
function stripParent(
  edge: RunGraphEdge,
  up: ReadonlyMap<string, string[]>,
): string | undefined {
  const chain = (id: string): string[] => [
    ...[...(up.get(id) ?? [])].reverse(),
    id,
  ];
  const a = chain(edge.from);
  const b = chain(edge.to);
  let last: string | undefined;
  for (let i = 0; i < Math.min(a.length, b.length) && a[i] === b[i]; i++) {
    last = a[i];
  }
  return last;
}

/** Places the model for `orientation`; null when the run has no steps. */
export function layoutRun(
  graph: PipelineRunGraph,
  model: RunModel,
  orientation: Orientation,
): CanvasLayout<RunNode, RunEdge> | null {
  if (model.nodes.length === 0) return null;
  const up = ancestorsOf(graph);
  const layoutNodes: LayoutNode[] = model.nodes.map((n) => {
    if (n.kind === "strip") {
      const parent = stripParent(n.edge, up);
      return {
        id: n.id,
        ...(parent === undefined ? {} : { parent }),
        width: STRIP_W,
        height: stripHeight(n),
      };
    }
    return {
      id: n.id,
      ...(n.step.parent === null ? {} : { parent: n.step.parent }),
      width: STEP_W,
      height: STEP_H,
    };
  });
  const laid = autoLayout(
    layoutNodes,
    model.edges.map((e) => ({ from: e.from, to: e.to })),
    {
      orientation,
      nodeGap: NODE_GAP,
      rankGap: RANK_GAP,
      padding: 16,
      header: 32,
    },
  );
  const byId = new Map<string, LayoutBox>(laid.boxes.map((b) => [b.id, b]));
  const absolute = (id: string): { x: number; y: number } => {
    const box = byId.get(id);
    if (box === undefined) return { x: 0, y: 0 };
    const base =
      box.parent === undefined ? { x: 0, y: 0 } : absolute(box.parent);
    return { x: base.x + box.x, y: base.y + box.y };
  };
  const holders = new Set(
    laid.boxes.flatMap((b) => (b.parent ? [b.parent] : [])),
  );
  const pitch =
    orientation === "horizontal" ? STEP_W + RANK_GAP : STEP_H + RANK_GAP;
  const columnOf = (id: string): number => {
    const at = absolute(id);
    return Math.max(
      0,
      Math.round((orientation === "horizontal" ? at.x : at.y) / pitch),
    );
  };
  const nodeById = new Map(model.nodes.map((n) => [n.id, n]));
  const nodes: PlacedNode<RunNode>[] = [];
  laid.boxes.forEach((box, index) => {
    const node = nodeById.get(box.id);
    if (node === undefined) return;
    nodes.push({
      node,
      ...(box.parent === undefined ? {} : { parent: box.parent }),
      container: holders.has(box.id),
      x: box.x,
      y: box.y,
      width: box.width,
      height: box.height,
      index,
      column: columnOf(box.id),
    });
  });
  const edges: PlacedEdge<RunEdge>[] = model.edges.map((edge) => ({
    edge,
    column: columnOf(edge.from),
  }));
  return { width: laid.width, height: laid.height, orientation, nodes, edges };
}

/** What a selected item lights: nodes (with the boxes that hold them), edges (and the strip of an expanded one). */
export function highlightOf(
  graph: PipelineRunGraph,
  path: { nodes: readonly string[]; edges: readonly string[] },
): { nodes: Set<string>; edges: Set<string> } {
  const up = ancestorsOf(graph);
  const nodes = new Set<string>();
  for (const id of path.nodes) {
    nodes.add(id);
    for (const a of up.get(id) ?? []) nodes.add(a);
  }
  const edges = new Set<string>();
  for (const id of path.edges) {
    edges.add(id);
    edges.add(`${id}#in`);
    edges.add(`${id}#out`);
    nodes.add(stripId(id));
  }
  return { nodes, edges };
}
