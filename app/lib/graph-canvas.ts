/**
 * Shapes the graph canvas (`GraphCanvas.vue`) draws, shared by the lineage graph of a turn (5-4) and
 * the provenance graph (7-3). A graph model places its nodes and edges in pixels (`CanvasLayout`);
 * the canvas only paints, moves the focus and animates.
 */

export type Orientation = "horizontal" | "vertical";

/** What the canvas needs of a node; the model adds the rest. */
export interface CanvasNode {
  id: string;
  kind: string;
  state: string;
  /** Full text for the tooltip; carries the id. */
  title: string;
  /** Accessible name. */
  aria: string;
  /** The key of the item the node stands for; null when none. */
  ref: string | null;
}

/** What the canvas needs of an edge. */
export interface CanvasEdge {
  id: string;
  from: string;
  to: string;
  /** Text at the middle of the edge; null when none. */
  label: string | null;
  dotted: boolean;
}

/** Where a node sits: its box. */
export interface PlacedNode<N> {
  node: N;
  x: number;
  y: number;
  width: number;
  height: number;
  /** Order in the graph, the delay of the entrance. */
  index: number;
  column: number;
}

export interface PlacedEdge<E> {
  edge: E;
  /** SVG path in canvas pixels. */
  d: string;
  /** Middle of the path, where the label sits. */
  mx: number;
  my: number;
  /** Column of the source of the edge: edges draw from the left or the top, column by column. */
  column: number;
}

export interface CanvasLayout<N, E> {
  width: number;
  height: number;
  nodes: PlacedNode<N>[];
  edges: PlacedEdge<E>[];
}

interface Box {
  x: number;
  y: number;
  width: number;
  height: number;
}

/**
 * Curve from the end of `a` to the start of `b` (right to left side when horizontal, bottom to top
 * when vertical) and its middle point, where the label sits.
 */
export function edgePath(
  a: Box,
  b: Box,
  orientation: Orientation,
): { d: string; mx: number; my: number } {
  const h = orientation === "horizontal";
  const x1 = h ? a.x + a.width : a.x + a.width / 2;
  const y1 = h ? a.y + a.height / 2 : a.y + a.height;
  const x2 = h ? b.x : b.x + b.width / 2;
  const y2 = h ? b.y + b.height / 2 : b.y;
  const c = h ? (x2 - x1) / 2 : (y2 - y1) / 2;
  const d = h
    ? `M${x1} ${y1} C${x1 + c} ${y1} ${x2 - c} ${y2} ${x2} ${y2}`
    : `M${x1} ${y1} C${x1} ${y1 + c} ${x2} ${y2 - c} ${x2} ${y2}`;
  return { d, mx: (x1 + x2) / 2, my: (y1 + y2) / 2 };
}
