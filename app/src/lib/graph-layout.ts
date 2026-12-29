/**
 * What the graphs of the canvas share once their boxes are placed: the text measures, the routed
 * layout (every edge routed around the cards, its label and arrowhead), and moving boxes by hand
 * (only the edges of what moved are routed again). The step graph, the lineage and the provenance
 * graph each place their own boxes and hand them to it. Pure apart from the text measures, which
 * are kept per page font.
 */
import type { LayoutBox } from "@/lib/auto-layout";
import {
  roundedPath,
  type CanvasEdge,
  type CanvasLayout,
  type CanvasNode,
  type Orientation,
  type PlacedEdge,
  type PlacedNode,
} from "@/lib/graph-canvas";
import type { Pt, Rect } from "@/lib/orthogonal-route";
import {
  HEADER,
  hitsOf,
  rectOf,
  routeEdges,
  type Base,
  type Routed,
} from "@/lib/graph-routing";

/** Radius of the corners of a route. */
const ROUTE_RADIUS = 10;

// ---- measuring text

let measurer: CanvasRenderingContext2D | null | undefined;
let family = "";
const measured = new Map<string, number>();
/** Changes when the measures are dropped, so the layouts kept for the old ones are not used. */
let epoch = 0;
/** The epoch of the measures: it changes when they are dropped. */
export const measureEpoch = (): number => epoch;
/** Forget every measured text (the web font arrived after the first layout): the next layout measures again. */
export function remeasure(): void {
  measured.clear();
  epoch++;
}
/** Width of `text` in the font of the page; a rough guess where there is no canvas to measure with. */
export function textWidth(text: string, weight: number, px: number): number {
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

/** Width of an edge label (13 px, medium) with its padding. */
const labelWidth = (text: string): number =>
  Math.ceil(textWidth(text, 500, 13)) + 12;

/** The space between two ranks: wide enough for the label of the widest edge, between `min` and `max`. */
export const rankGapOf = (
  labels: readonly (string | null)[],
  min: number,
  max: number,
): number => {
  const widths = labels.map((l) => (l === null ? 0 : labelWidth(l)));
  return Math.min(max, Math.max(min, Math.max(0, ...widths) + 18));
};

// ---- placing

/** The boxes of a layout with their absolute places, the nodes of each container and the chain of containers above a node. */
export function makeBase(laid: {
  width: number;
  height: number;
  boxes: LayoutBox[];
}): Base {
  const byId = new Map(laid.boxes.map((box) => [box.id, box]));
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
  for (const box of laid.boxes) place(box.id);
  const kids = new Map<string | undefined, string[]>();
  const lastRow = new Map<string | undefined, number>();
  for (const box of laid.boxes) {
    kids.set(box.parent, [...(kids.get(box.parent) ?? []), box.id]);
    lastRow.set(box.parent, Math.max(lastRow.get(box.parent) ?? 0, box.row));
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

/** The routes each layout was made with, to keep those that a move leaves alone. */
const routesOf = new WeakMap<object, ReadonlyMap<string, Routed>>();

/** An edge as the canvas draws it: its route, label place and arrowhead; just its column when it has no route (the canvas draws a curve). `pitch` is the width of a column, for the order edges appear in. */
function placedEdgeOf<E extends CanvasEdge>(
  base: Base,
  edge: E,
  route: Routed | undefined,
  pitch: number,
): PlacedEdge<E> {
  const column = Math.max(0, Math.round(rectOf(base, edge.from).x / pitch));
  if (route === undefined) return { edge, column };
  const end = route.points.at(-1);
  const before = route.points.at(-2);
  return {
    edge,
    column,
    d: roundedPath(route.points, ROUTE_RADIUS),
    mx: route.label.x,
    my: route.label.y,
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
}

/**
 * The layout of the canvas for placed boxes: the nodes as they are and every edge routed around the
 * cards. `pitch`: width of a column, which orders the entrance of the edges.
 */
export function routedLayout<N extends CanvasNode, E extends CanvasEdge>(
  base: Base,
  nodes: PlacedNode<N>[],
  edges: readonly E[],
  orientation: Orientation,
  pitch: number,
): CanvasLayout<N, E> {
  const routes = routeEdges(base, { edges }, orientation, labelWidth);
  const layout = {
    width: base.width,
    height: base.height,
    orientation,
    nodes,
    edges: edges.map((edge) =>
      placedEdgeOf(base, edge, routes.get(edge.id), pitch),
    ),
  };
  routesOf.set(layout, routes);
  return layout;
}

/** The `Base` of a layout of the given size, with `nodes` at the places they are given. */
export function baseOfLayout<N extends CanvasNode>(
  size: { width: number; height: number },
  nodes: readonly PlacedNode<N>[],
): Base {
  return makeBase({
    width: size.width,
    height: size.height,
    boxes: nodes.map((p) => ({
      id: p.node.id,
      ...(p.parent === undefined ? {} : { parent: p.parent }),
      x: p.x,
      y: p.y,
      width: p.width,
      height: p.height,
      row: 0,
    })),
  });
}

/** Search states all the routes of one drop may take (about 10 ms): past that the new routes are the cheap ones. */
const MOVE_WORK = 30_000;

/**
 * The layout after a drop (`moved`: the new place of each box moved in this drop, relative to its
 * container). No new fold and no new fit. A moved box takes its steps with it. Only the edges of
 * what moved are routed again (those whose two ends moved together are carried along as they are),
 * and the edges that a moved card or a moved title row now covers; every other edge keeps the route
 * and label it has on screen, also those of earlier drops.
 */
export function moveNodes<N extends CanvasNode, E extends CanvasEdge>(
  layout: CanvasLayout<N, E>,
  moved: ReadonlyMap<string, { x: number; y: number }>,
  pitch: number,
): CanvasLayout<N, E> {
  const before = routesOf.get(layout) ?? new Map<string, Routed>();
  const nodes = layout.nodes.map((p) => ({ ...p, ...moved.get(p.node.id) }));
  const base = baseOfLayout(layout, nodes);
  const was = baseOfLayout(layout, layout.nodes);
  /** How far a box is from where it was (a box in a moved box moves with it). */
  const shiftOf = (id: string): Pt => {
    const now = rectOf(base, id);
    const old = rectOf(was, id);
    return { x: now.x - old.x, y: now.y - old.y };
  };
  const same = (a: Pt, b: Pt): boolean =>
    Math.abs(a.x - b.x) < 0.01 && Math.abs(a.y - b.y) < 0.01;
  // What a route may not cross: each card, and the title row of each container.
  const solids = layout.nodes.map((p) => {
    const r = rectOf(base, p.node.id);
    return {
      by: shiftOf(p.node.id),
      rect: base.kids.has(p.node.id) ? { ...r, height: HEADER } : r,
    };
  });
  const edges = layout.edges.map((p) => p.edge);
  const edgeById = new Map(edges.map((e) => [e.id, e]));
  const carried = new Map<string, Routed>();
  const redo = new Set<string>();
  for (const [id, r] of before) {
    const e = edgeById.get(id);
    if (e === undefined) continue;
    const by = shiftOf(e.from);
    const together = same(by, shiftOf(e.to));
    const points = r.points.map((q) => ({ x: q.x + by.x, y: q.y + by.y }));
    const others = solids.filter((c) => !same(c.by, by)).map((c) => c.rect);
    if (!together || hitsOf(points, others) > 0) {
      redo.add(id);
    } else {
      carried.set(id, {
        points,
        label: { x: r.label.x + by.x, y: r.label.y + by.y },
      });
    }
  }
  const routes = routeEdges(
    base,
    { edges },
    layout.orientation ?? "horizontal",
    labelWidth,
    {
      routes: carried,
      redo,
      work: MOVE_WORK,
    },
  );
  const moving = {
    ...layout,
    nodes,
    edges: edges.map((edge) =>
      placedEdgeOf(base, edge, routes.get(edge.id), pitch),
    ),
  };
  routesOf.set(moving, routes);
  return moving;
}
