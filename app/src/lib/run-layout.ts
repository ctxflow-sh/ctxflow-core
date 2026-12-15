/**
 * The layout of the step graph of a run for a canvas of a given size. Left to right, long chains are
 * folded into rows at the width that the canvas fits at the largest zoom (`autoLayout` places the
 * boxes, `run-routing.ts` the routes and labels); on a phone the flow is top to bottom, curved and not
 * folded. Pure apart from the text measures, which are kept per page font.
 */
import type { PipelineRunGraph } from "#shared/pipelines";
import { autoLayout, type LayoutNode } from "@/lib/auto-layout";
import {
  FILL_INSETS,
  roundedPath,
  type CanvasLayout,
  type Orientation,
  type PlacedEdge,
  type PlacedNode,
} from "@/lib/graph-canvas";
import type { Rect } from "@/lib/orthogonal-route";
import type { RunEdge, RunModel, RunStepNode } from "@/lib/run-graph";
import {
  HEADER,
  ROW_GAP,
  rectOf,
  routeEdges,
  type Base,
} from "@/lib/run-routing";

/** Height of a step card; its width follows its name, within these bounds. */
const STEP_H = 50;
const STEP_MIN_W = 140;
const STEP_MAX_W = 250;
/** Space between two cards of a rank, and between a box and its steps. */
const NODE_GAP = 14;
const PAD = 18;
/** Space between two ranks: wide enough for the label of the widest edge, within these bounds. */
const RANK_MIN = 80;
const RANK_MAX = 140;
/** Radius of the corners of a route. */
const ROUTE_RADIUS = 10;

// ---- measuring text

let measurer: CanvasRenderingContext2D | null | undefined;
let family = "";
const measured = new Map<string, number>();
/** Changes when the measures are dropped, so the layouts kept for the old ones are not used. */
let epoch = 0;
/** Forget every measured text (the web font arrived after the first layout): the next layout measures again. */
export function remeasure(): void {
  measured.clear();
  epoch++;
}
/** Width of `text` in the font of the page; a rough guess where there is no canvas to measure with. */
function textWidth(text: string, weight: number, px: number): number {
  const key = `${weight}|${px}|${text}`;
  const known = measured.get(key);
  if (known !== undefined) return known;
  if (measurer === undefined) {
    const has = typeof document !== "undefined";
    measurer = has ? document.createElement("canvas").getContext("2d") : null;
    family = has ? getComputedStyle(document.body).fontFamily : "";
  }
  let width = text.length * px * 0.6;
  if (measurer !== null) {
    measurer.font = `${weight} ${px}px ${family}`;
    width = measurer.measureText(text).width;
  }
  measured.set(key, width);
  return width;
}

/** Width of a step card: its name (14 px, medium) with the icon and the padding, within bounds. */
const stepWidth = (name: string): number =>
  Math.min(
    STEP_MAX_W,
    Math.max(STEP_MIN_W, Math.ceil(textWidth(name, 500, 14)) + 50),
  );
/** Width of an edge label (13 px, medium) with its padding. */
const labelWidth = (text: string): number =>
  Math.ceil(textWidth(text, 500, 13)) + 12;

// ---- placing

/** Places the steps for `orientation`, folding wide levels to `wrap` pixels; null when the run has no steps. */
function placeBase(
  graph: PipelineRunGraph,
  model: RunModel,
  orientation: Orientation,
  wrap: number,
  rankGap: number,
  fill: "balanced" | "full",
): Base | null {
  if (model.nodes.length === 0) return null;
  const layoutNodes: LayoutNode[] = model.nodes.map((n) => ({
    id: n.id,
    ...(n.step.parent === null ? {} : { parent: n.step.parent }),
    width: stepWidth(n.step.name),
    height: STEP_H,
  }));
  const laid = autoLayout(
    layoutNodes,
    model.edges.map((e) => ({ from: e.from, to: e.to })),
    {
      orientation,
      nodeGap: NODE_GAP,
      rankGap,
      padding: PAD,
      header: HEADER,
      rowGap: ROW_GAP,
      wrap,
      fill,
    },
  );
  const byId = new Map(laid.boxes.map((b) => [b.id, b]));
  const abs = new Map<string, Rect>();
  const place = (id: string): Rect => {
    const known = abs.get(id);
    if (known !== undefined) return known;
    const box = byId.get(id);
    if (box === undefined) return { x: 0, y: 0, width: 0, height: 0 };
    const base = box.parent === undefined ? { x: 0, y: 0 } : place(box.parent);
    const rect = {
      x: base.x + box.x,
      y: base.y + box.y,
      width: box.width,
      height: box.height,
    };
    abs.set(id, rect);
    return rect;
  };
  for (const b of laid.boxes) place(b.id);
  const kids = new Map<string | undefined, string[]>();
  const lastRow = new Map<string | undefined, number>();
  for (const b of laid.boxes) {
    kids.set(b.parent, [...(kids.get(b.parent) ?? []), b.id]);
    lastRow.set(b.parent, Math.max(lastRow.get(b.parent) ?? 0, b.row));
  }
  const chain = (id: string): string[] => {
    const out: string[] = [];
    for (
      let cur: string | undefined = id;
      cur !== undefined;
      cur = byId.get(cur)?.parent
    ) {
      out.unshift(cur);
    }
    return out;
  };
  return {
    width: laid.width,
    height: laid.height,
    rows: [...lastRow.values()].reduce((n, r) => n + r + 1, 0),
    boxes: laid.boxes,
    abs,
    kids,
    chain,
  };
}

/** The layout of the canvas for a placed run: the nodes and, left to right, the routes. */
function finish(
  model: RunModel,
  base: Base,
  orientation: Orientation,
): CanvasLayout<RunStepNode, RunEdge> {
  const nodeById = new Map(model.nodes.map((n) => [n.id, n]));
  const nodes: PlacedNode<RunStepNode>[] = [];
  base.boxes.forEach((box, index) => {
    const node = nodeById.get(box.id);
    if (node === undefined) return;
    nodes.push({
      node,
      ...(box.parent === undefined ? {} : { parent: box.parent }),
      container: base.kids.has(box.id),
      x: box.x,
      y: box.y,
      width: box.width,
      height: box.height,
      index,
      column: Math.max(
        0,
        Math.round(rectOf(base, box.id).x / (STEP_MIN_W + RANK_MIN)),
      ),
    });
  });
  const routes = routeEdges(base, model, orientation, labelWidth);
  const edges: PlacedEdge<RunEdge>[] = model.edges.map((edge) => {
    const column = Math.max(
      0,
      Math.round(rectOf(base, edge.from).x / (STEP_MIN_W + RANK_MIN)),
    );
    const r = routes.get(edge.id);
    if (r === undefined) return { edge, column };
    const end = r.points.at(-1);
    const before = r.points.at(-2);
    return {
      edge,
      column,
      d: roundedPath(r.points, ROUTE_RADIUS),
      mx: r.label.x,
      my: r.label.y,
      ...(end === undefined || before === undefined
        ? {}
        : {
            arrow: {
              x: end.x,
              y: end.y,
              dx: Math.sign(end.x - before.x),
              dy: Math.sign(end.y - before.y),
            },
          }),
    };
  });
  return { width: base.width, height: base.height, orientation, nodes, edges };
}

// ---- choosing the fold

/** Zoom the canvas fits a layout at: the whole of it between the insets, never past 1. */
function zoomOf(base: Base, room: number, height: number): number {
  const availW = Math.max(room - FILL_INSETS.left - FILL_INSETS.right, 1);
  const availH = Math.max(height - FILL_INSETS.top - FILL_INSETS.bottom, 1);
  return Math.min(
    1,
    availW / Math.max(base.width, 1),
    availH / Math.max(base.height, 1),
  );
}

/** Multiples of the canvas width a layout is folded to, widest first; the search then refines around the best. */
const WRAPS = [3, 2.2, 1.6, 1.2, 0.9, 0.65] as const;
/** A layout within this share of the best zoom is as good: the one with fewer rows wins. */
const ZOOM_TIE = 0.97;

const memo = new WeakMap<
  RunModel,
  Map<string, CanvasLayout<RunStepNode, RunEdge>>
>();
/** What tells one fold from another: the size and the place of every box. */
const foldSignature = (base: Base): string =>
  base.boxes
    .map((b) => `${b.id}:${b.x},${b.y},${b.width},${b.height}`)
    .join(";");

/** The size is rounded so that dragging the panel or resizing the window lays out once per step, not per frame. */
const QUANTUM = 24;

/**
 * Places the run for a canvas of `room` x `height` pixels. Left to right, it tries a few widths at
 * which to fold long chains into rows and takes the one the canvas fits at the largest zoom (the
 * one with fewer rows when the zooms are about equal); every edge is then routed around the cards.
 * On a phone the flow is top to bottom, curved and not folded. Results are kept per model and size.
 */
export function layoutRun(
  graph: PipelineRunGraph,
  model: RunModel,
  orientation: Orientation,
  room: number,
  height: number,
): CanvasLayout<RunStepNode, RunEdge> | null {
  if (model.nodes.length === 0) return null;
  const qRoom = Math.max(QUANTUM, Math.round(room / QUANTUM) * QUANTUM);
  const qHeight = Math.max(QUANTUM, Math.round(height / QUANTUM) * QUANTUM);
  const key = `${epoch}|${orientation}|${qRoom}|${qHeight}`;
  const cache = memo.get(model) ?? new Map();
  memo.set(model, cache);
  const known = cache.get(key);
  if (known !== undefined) return known;

  const labels = model.edges.flatMap((e) =>
    e.label === null || e.label === "" ? [] : [labelWidth(e.label)],
  );
  const rankGap = Math.min(
    RANK_MAX,
    Math.max(RANK_MIN, Math.max(0, ...labels) + 18),
  );
  const unfolded = placeBase(
    graph,
    model,
    orientation,
    Infinity,
    rankGap,
    "balanced",
  );
  if (unfolded === null) return null;
  let chosen = unfolded;
  if (orientation === "horizontal") {
    const tried = [{ base: unfolded, zoom: zoomOf(unfolded, qRoom, qHeight) }];
    const attempt = (wrap: number, fill: "balanced" | "full"): void => {
      if (wrap >= unfolded.width - 1) return;
      const base = placeBase(graph, model, orientation, wrap, rankGap, fill);
      // The same fold from another width or fill is kept once.
      if (
        base === null ||
        tried.some(
          (t) =>
            Math.abs(t.base.width - base.width) < 2 &&
            Math.abs(t.base.height - base.height) < 2,
        )
      ) {
        return;
      }
      tried.push({ base, zoom: zoomOf(base, qRoom, qHeight) });
    };
    for (const k of WRAPS) {
      attempt(qRoom * k, "balanced");
      attempt(qRoom * k, "full");
    }
    const widths = tried.map((t) => t.base.width).sort((a, b) => a - b);
    const top = tried.reduce((a, b) => (b.zoom > a.zoom ? b : a), {
      base: unfolded,
      zoom: -1,
    });
    const at = widths.indexOf(top.base.width);
    // Between the best width and its neighbours.
    for (const other of [widths[at - 1], widths[at + 1]]) {
      if (other !== undefined) {
        attempt((other + top.base.width) / 2, "balanced");
      }
    }
    const best = Math.max(...tried.map((t) => t.zoom));
    /** How much of the canvas the layout takes at its zoom: of two equal ones, the one that fills the canvas better wins. */
    const fill = (t: { base: Base; zoom: number }): number =>
      t.zoom * t.zoom * t.base.width * t.base.height;
    const fine = tried
      .filter((t) => t.zoom >= best * ZOOM_TIE)
      .sort((a, b) => a.base.rows - b.base.rows || fill(b) - fill(a));
    chosen = fine[0]?.base ?? unfolded;
  }
  // Another size that folds the run the same way keeps the routes: they are what costs.
  const fold = `fold|${epoch}|${orientation}|${foldSignature(chosen)}`;
  const layout = cache.get(fold) ?? finish(model, chosen, orientation);
  cache.set(fold, layout);
  cache.set(key, layout);
  return layout;
}
