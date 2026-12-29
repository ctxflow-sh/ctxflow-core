/**
 * Shapes the graph canvas (`FlowCanvas.vue`) draws, shared by the lineage graph of a turn, the
 * provenance graph and the step graph. A graph model places its nodes and edges in pixels
 * (`CanvasLayout`); the canvas only paints, moves the focus and animates.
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
  /** The edge goes back to an earlier node of the flow (a step that outputs what it took): it is routed as an arc under or over the two nodes, from and to the sides the flow does not run through. */
  loop?: boolean;
}

/** Where a node sits: its box. */
export interface PlacedNode<N> {
  node: N;
  /** Id of the container node this one sits in; `x` and `y` are then relative to that container. */
  parent?: string;
  /** The node is a box that holds other nodes (they name it as `parent`). */
  container?: boolean;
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
  /**
   * SVG path in canvas pixels and the middle of it, where the label sits. Left out: the canvas
   * draws a curve between the two nodes, for the owner that only places boxes.
   */
  d?: string;
  mx?: number;
  my?: number;
  /** Where the line ends and the way it is heading there, for the arrowhead (a unit step: `dx`, `dy` in -1, 0, 1). Left out: the canvas takes the target node's side. */
  arrow?: { x: number; y: number; dx: number; dy: number };
  /** Column of the source of the edge: edges draw from the left or the top, column by column. */
  column: number;
}

/** Space the canvas keeps free around the fitted graph for the zoom buttons (left) and the edges of the box, in pixels. A model that chooses its layout by the zoom reads it too. */
export const CANVAS_INSETS = {
  left: 60,
  right: 12,
  top: 12,
  bottom: 12,
} as const;

export interface CanvasLayout<N, E> {
  width: number;
  height: number;
  /** The way the graph reads: where the edges leave a node and arrive. Default horizontal. */
  orientation?: Orientation;
  nodes: PlacedNode<N>[];
  edges: PlacedEdge<E>[];
}

/**
 * The props of the graph canvas, one declaration for `FlowCanvas.vue` and for `LazyFlowCanvas.vue`
 * (the typed entry that loads it on demand).
 */
export interface FlowCanvasProps<N extends CanvasNode, E extends CanvasEdge> {
  /** Places the graph for `room` pixels; null when there is nothing to draw. */
  build: (room: number) => CanvasLayout<N, E> | null;
  /** Name of the graph for assistive tech. */
  label: string;
  /** Test id of the root of the canvas. */
  testid: string;
  /** Smallest zoom of the first view. A graph that would fit smaller starts at this zoom, from its top left corner; the minimap shows the rest. Default: always fit the whole graph. */
  fitMinZoom?: number;
  /** The canvas takes a height of its own from the graph: its content at the fit zoom, held between `min` pixels and `maxViewport` (a share of the window height, 0 to 1). Default: it fills its parent. */
  height?: { min: number; maxViewport: number };
  /** The graph is inside a page or a sheet that scrolls: the plain wheel scrolls it, the zoom is ctrl / cmd + wheel, pinch or the buttons. Default: the wheel pans. */
  scrollsPage?: boolean;
  /** Zoom buttons and fit-to-view. */
  controls?: boolean;
  minimap?: boolean;
  /** Dotted background. */
  background?: boolean;
  /** The node is a button (emits `press`); else a labelled image. */
  pressable: (node: N) => boolean;
  /** Border and background classes of a node. */
  look: (node: N) => string;
  /** Where a node leads when it is a link (a real anchor: new tab, middle click); undefined for a button or an image. */
  hrefOf?: (node: N) => string | undefined;
  /** `aria-expanded` of a node that toggles; undefined for none. */
  expandedOf?: (node: N) => boolean | undefined;
  edgeClass: (edge: E) => string;
  /** Draw an arrowhead at the target end of every edge (the way the graph reads). */
  arrows?: boolean;
  /** `aria-expanded` of a pressable edge that opens something (see `overlayEdge`); undefined for none. */
  edgeExpandedOf?: (edge: E) => boolean | undefined;
  /** Id of the edge the `overlay` slot is anchored to, at the middle of the edge: the panel follows pan and zoom, keeps its own size and does not move the layout. Null: no overlay. */
  overlayEdge?: string | null;
  /** Edges are buttons (emit `pressEdge`): one focusable control at the middle of each; all of them, or those the function accepts. */
  edgesPressable?: boolean | ((edge: E) => boolean);
  /** Accessible name of a pressable edge. Default: its label, else "<from> to <to>" by the names of the nodes. */
  edgeLabelOf?: (edge: E) => string;
  /** Extra attributes of a node and of an edge (`data-*`). */
  nodeAttrs?: (node: N) => Record<string, string | undefined>;
  edgeAttrs?: (edge: E) => Record<string, string | undefined>;
  /** Class of the text of an edge label. */
  labelClass?: string;
  /** The reader can drag the nodes (a pointer convenience): `move` says where each one ended. A node stays inside its container, and a container takes its nodes with it. */
  draggable?: boolean;
  /** Some node was moved: the reset button shows (`resetLayout`). Only with `draggable`. */
  moved?: boolean;
  /** Ids to stand out: the rest is dimmed. Null: nothing is dimmed. */
  highlight?: {
    nodes: ReadonlySet<string>;
    edges: ReadonlySet<string>;
  } | null;
}

export interface FlowCanvasEmits<N, E> {
  press: [node: N];
  pressEdge: [edge: E];
  /** A click on the empty canvas (not on a node or an edge). */
  pressPane: [];
  /** A drag ended: the nodes that were grabbed, at their new place (relative to their container). The owner places the graph again with them; until it does the canvas shows the new places. */
  move: [places: { id: string; x: number; y: number }[]];
  /** The reset button was pressed: the owner puts the nodes back and the canvas fits the view. */
  resetLayout: [];
}

/** What the canvas exposes to its owner. */
export interface FlowCanvasHandle {
  /** Moves the focus to the node `id`. */
  focusNode: (id: string) => Promise<void>;
  /** Moves the focus to the button of the pressable edge `id`. */
  focusEdge: (id: string) => Promise<void>;
  fit: () => void;
}

export interface FlowCanvasSlots<N, E> {
  /** Content of a node (the header of a container). */
  node(props: { node: N; container: boolean }): unknown;
  /** Panel anchored to the edge `overlayEdge`; it is a plain box of the canvas, at screen scale. */
  overlay(props: { edge: E }): unknown;
}

/**
 * An orthogonal route through `points` with the corners rounded by `radius` (less where a segment is
 * too short to hold it): for an edge that leaves its row, runs along the gap between rows and
 * comes back, which a curve between the two ends would draw across the cards.
 */
export function roundedPath(
  points: readonly { x: number; y: number }[],
  radius: number,
): string {
  const [start, ...rest] = points;
  if (start === undefined) return "";
  let d = `M${start.x} ${start.y}`;
  rest.forEach((b, i) => {
    const a = points[i];
    const c = points[i + 2];
    if (a === undefined) return;
    if (c === undefined) {
      d += ` L${b.x} ${b.y}`;
      return;
    }
    const d1 = Math.hypot(b.x - a.x, b.y - a.y);
    const d2 = Math.hypot(c.x - b.x, c.y - b.y);
    const r = Math.min(radius, d1 / 2, d2 / 2);
    if (r === 0) {
      d += ` L${b.x} ${b.y}`;
      return;
    }
    const inX = b.x + ((a.x - b.x) / d1) * r;
    const inY = b.y + ((a.y - b.y) / d1) * r;
    const outX = b.x + ((c.x - b.x) / d2) * r;
    const outY = b.y + ((c.y - b.y) / d2) * r;
    d += ` L${inX} ${inY} Q${b.x} ${b.y} ${outX} ${outY}`;
  });
  return d;
}
