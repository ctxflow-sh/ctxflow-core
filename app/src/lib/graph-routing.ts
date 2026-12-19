/**
 * Routes and label places of a graph on the canvas (the step graph, the lineage and the provenance
 * graph): every edge is routed around the cards (see
 * `orthogonal-route.ts`), spread over the sides of the nodes it joins, and its label is put on a free
 * stretch of the route. Pure; the layout of each graph places the boxes and calls it.
 */
import type { LayoutBox } from "@/lib/auto-layout";
import type { CanvasEdge, Orientation } from "@/lib/graph-canvas";
import {
  markUsed,
  newUsed,
  routeOrthogonal,
  type Port,
  type UsedSegments,
  type Pt,
  type Rect,
} from "@/lib/orthogonal-route";

/** Title row of a box that holds steps, and space between two rows of a folded level: the layout and the routes share them. */
export const HEADER = 28;
export const ROW_GAP = 46;
/** Height of an edge label (`text-[13px]` with its padding). */
const LABEL_H = 24;

/** The layout the routes are made over: the size, the boxes and the absolute place of every node. */
export interface Base {
  width: number;
  height: number;
  /** Rows of every folded level, added up: how much the layout is folded. */
  rows: number;
  boxes: LayoutBox[];
  /** The absolute box of every node. */
  abs: Map<string, Rect>;
  /** Ids of the nodes in each container (`undefined`: the top level). */
  kids: Map<string | undefined, string[]>;
  chain: (id: string) => string[];
}

/** The absolute box of a node. */
export const rectOf = (base: Base, id: string): Rect =>
  base.abs.get(id) ?? { x: 0, y: 0, width: 0, height: 0 };

/** Boxes a route between `u` and `v` must keep clear of: every other step, every other box as a whole, and the title row of the boxes around the two ends (the route enters them through a side). */
function obstaclesFor(
  base: Base,
  u: string,
  v: string,
  level: string | undefined,
  below: ReadonlySet<string>,
): Rect[] {
  const out: Rect[] = [];
  const walk = (at: string | undefined): void => {
    for (const id of base.kids.get(at) ?? []) {
      const r = rectOf(base, id);
      const holder = base.kids.has(id);
      if (!below.has(id) || !holder || id === u || id === v) {
        out.push(r);
        continue;
      }
      out.push({ x: r.x, y: r.y, width: r.width, height: HEADER });
      walk(id);
    }
  };
  walk(level);
  if (level !== undefined) {
    const r = rectOf(base, level);
    out.push({ x: r.x, y: r.y, width: r.width, height: HEADER });
  }
  return out;
}

const grow = (r: Rect, by: number): Rect => ({
  x: r.x - by,
  y: r.y - by,
  width: r.width + 2 * by,
  height: r.height + 2 * by,
});
const overlaps = (a: Rect, b: Rect): boolean =>
  a.x < b.x + b.width &&
  b.x < a.x + a.width &&
  a.y < b.y + b.height &&
  b.y < a.y + a.height;
const intersection = (a: Rect, b: Rect): Rect | null => {
  const x = Math.max(a.x, b.x);
  const y = Math.max(a.y, b.y);
  const w = Math.min(a.x + a.width, b.x + b.width) - x;
  const h = Math.min(a.y + a.height, b.y + b.height) - y;
  return w > 0 && h > 0 ? { x, y, width: w, height: h } : null;
};
/** An axis-parallel segment goes through the inside of `r`. */
function segmentHits(a: Pt, b: Pt, r: Rect): boolean {
  const x0 = Math.min(a.x, b.x);
  const x1 = Math.max(a.x, b.x);
  const y0 = Math.min(a.y, b.y);
  const y1 = Math.max(a.y, b.y);
  return x1 > r.x && x0 < r.x + r.width && y1 > r.y && y0 < r.y + r.height;
}
const pathLength = (pts: readonly Pt[]): number =>
  pts.reduce(
    (n, p, i) =>
      i === 0
        ? 0
        : n +
          Math.hypot(p.x - (pts[i - 1]?.x ?? 0), p.y - (pts[i - 1]?.y ?? 0)),
    0,
  );
/** The point at `t` (0..1) of the length of a route. */
function pointAt(pts: readonly Pt[], t: number): Pt {
  let left = pathLength(pts) * t;
  for (let i = 1; i < pts.length; i++) {
    const a = pts[i - 1];
    const b = pts[i];
    if (a === undefined || b === undefined) continue;
    const len = Math.hypot(b.x - a.x, b.y - a.y);
    if (left <= len || i === pts.length - 1) {
      const f = len === 0 ? 0 : Math.min(left / len, 1);
      return { x: a.x + (b.x - a.x) * f, y: a.y + (b.y - a.y) * f };
    }
    left -= len;
  }
  return pts[0] ?? { x: 0, y: 0 };
}

/** Routes of an earlier layout to keep as they are, but those to `redo`; `work` caps the search states of the new ones. */
interface Kept {
  routes: ReadonlyMap<string, Routed>;
  redo: ReadonlySet<string>;
  work?: number;
}

export interface Routed {
  points: Pt[];
  label: Pt;
}

type Side = "right" | "left" | "bottom" | "top";

/** A port on a side of `r`, `d` pixels along it from the middle. Ports on the side the flow runs through cost nothing. */
function portOn(r: Rect, side: Side, d: number, horizontal: boolean): Port {
  const sideways = side === "right" || side === "left";
  const penalty = sideways === horizontal ? 0 : 60;
  const midY = r.y + r.height / 2 + d;
  const midX = r.x + r.width / 2 + d;
  switch (side) {
    case "right":
      return { x: r.x + r.width, y: midY, dx: 1, dy: 0, penalty };
    case "left":
      return { x: r.x, y: midY, dx: -1, dy: 0, penalty };
    case "bottom":
      return { x: midX, y: r.y + r.height, dx: 0, dy: 1, penalty };
    case "top":
      return { x: midX, y: r.y, dx: 0, dy: -1, penalty };
  }
}

/** The edges grouped by one of their ends. */
function groupEdges(
  edges: readonly CanvasEdge[],
  end: (e: CanvasEdge) => string,
): Map<string, CanvasEdge[]> {
  const groups = new Map<string, CanvasEdge[]>();
  for (const e of edges) groups.set(end(e), [...(groups.get(end(e)) ?? []), e]);
  return groups;
}

/** Edges that do not join a container with something inside it. */
function routableEdges(
  base: Base,
  model: { edges: readonly CanvasEdge[] },
): CanvasEdge[] {
  return model.edges.filter(
    (e) =>
      !base.chain(e.from).includes(e.to) && !base.chain(e.to).includes(e.from),
  );
}

/** The edges that use a side of a node, and the node they come from or go to. */
interface Fan {
  edges: Map<string, CanvasEdge[]>;
  other: (e: CanvasEdge) => string;
}

/** Where along a side of `node` the edge `e` leaves or arrives: the edges that use the side are spread over it, in the order of their other ends, so lines do not meet at the node. */
function offsetOf(
  base: Base,
  fan: Fan,
  node: string,
  e: CanvasEdge,
  axis: "x" | "y",
): number {
  const middle = (id: string): number => {
    const r = rectOf(base, id);
    return axis === "y" ? r.y + r.height / 2 : r.x + r.width / 2;
  };
  const list = [...(fan.edges.get(node) ?? [])].sort(
    (p, q) => middle(fan.other(p)) - middle(fan.other(q)),
  );
  if (list.length < 2) return 0;
  const r = rectOf(base, node);
  const step = Math.min(
    16,
    ((axis === "y" ? r.height : r.width) - 18) / (list.length - 1),
  );
  return (list.indexOf(e) - (list.length - 1) / 2) * step;
}

/** The container both ends are in (the one the route stays inside) and the containers below it. */
function commonLevel(
  base: Base,
  e: CanvasEdge,
): { level: string | undefined; below: Set<string> } {
  const a = base.chain(e.from);
  const b = base.chain(e.to);
  let depth = 0;
  while (depth < a.length && depth < b.length && a[depth] === b[depth]) depth++;
  return {
    level: depth === 0 ? undefined : a[depth - 1],
    below: new Set([...a.slice(depth), ...b.slice(depth)]),
  };
}

/** Grid points the searches of one layout may use together; the edges after that take the cheap route. */
const ROUTE_BUDGET = 150_000;
/** Space kept between a route and the frame of the container it runs in. */
const FRAME_CLEAR = 8;

/** The cards and title rows that a route goes through. */
export function hitsOf(
  points: readonly Pt[],
  obstacles: readonly Rect[],
): number {
  return points.slice(1).reduce((n, q, i) => {
    const p = points[i];
    return p === undefined
      ? n
      : n + obstacles.filter((r) => segmentHits(p, q, r)).length;
  }, 0);
}

/**
 * A route with no search, for what the budget leaves: three straight stretches through the
 * channel between the two ends (a column gap, or a row gap), the one that goes through the fewest
 * cards (then the shortest) of a few positions of the channel. Always orthogonal.
 */
function cheapRoute(
  from: Rect,
  to: Rect,
  obstacles: readonly Rect[],
  horizontal: boolean,
): Pt[] {
  const fy = from.y + from.height / 2;
  const ty = to.y + to.height / 2;
  const fx = from.x + from.width / 2;
  const tx = to.x + to.width / 2;
  const fr = from.x + from.width;
  const candidates: Pt[][] = [];
  if (to.x >= fr + 24) {
    for (const t of [0.5, 0.25, 0.75]) {
      const x = fr + (to.x - fr) * t;
      candidates.push([
        { x: fr, y: fy },
        { x, y: fy },
        { x, y: ty },
        { x: to.x, y: ty },
      ]);
    }
  }
  const below = to.y >= from.y + from.height + 8;
  const above = to.y + to.height <= from.y - 8;
  if (below || above || (!horizontal && candidates.length === 0)) {
    const start = below ? from.y + from.height : from.y;
    const end = below ? to.y : to.y + to.height;
    for (const t of [0.5, 0.25, 0.75]) {
      const y = start + (end - start) * t;
      candidates.push([
        { x: fx, y: start },
        { x: fx, y },
        { x: tx, y },
        { x: tx, y: end },
      ]);
    }
  }
  if (candidates.length === 0) {
    // Same band and backwards: under both, into the bottom of the target.
    const y = Math.max(from.y + from.height, to.y + to.height) + ROW_GAP / 2;
    candidates.push([
      { x: fx, y: from.y + from.height },
      { x: fx, y },
      { x: tx, y },
      { x: tx, y: to.y + to.height },
    ]);
  }
  const score = (c: Pt[]): number =>
    hitsOf(c, obstacles) * 100_000 + pathLength(c);
  return candidates.reduce(
    (m, c) => (score(c) < score(m) ? c : m),
    candidates[0] ?? [],
  );
}

/** The sides and offsets of the ports of an edge: a loop uses the sides the flow does not run through. */
function portsOf(
  loop: boolean,
  horizontal: boolean,
  ends: (
    outs: [Side, Side],
    ins: [Side, Side],
    offs: { out: [number, number]; in: [number, number] },
  ) => [Port[], Port[]],
  o: { outX: number; outY: number; inX: number; inY: number },
): [Port[], Port[]] {
  if (loop) {
    return horizontal
      ? ends(["bottom", "top"], ["bottom", "top"], {
          out: [o.outX, o.outX],
          in: [o.inX, o.inX],
        })
      : ends(["right", "left"], ["right", "left"], {
          out: [o.outY, o.outY],
          in: [o.inY, o.inY],
        });
  }
  return horizontal
    ? ends(["right", "bottom"], ["left", "top"], {
        out: [o.outY, o.outX],
        in: [o.inY, o.inX],
      })
    : ends(["bottom", "right"], ["top", "left"], {
        out: [o.outX, o.outY],
        in: [o.inX, o.inY],
      });
}

/** The route of one edge: searched around the cards while the budget lasts, else the cheap one. */
function routeOne(
  base: Base,
  e: CanvasEdge,
  fans: { out: Fan; into: Fan },
  horizontal: boolean,
  used: UsedSegments,
  budget: { left: number; work?: number },
): Pt[] {
  const { level, below } = commonLevel(base, e);
  const from = rectOf(base, e.from);
  const to = rectOf(base, e.to);
  const off = (fan: Fan, node: string, axis: "x" | "y"): number =>
    offsetOf(base, fan, node, e, axis);
  const outY = off(fans.out, e.from, "y");
  const outX = off(fans.out, e.from, "x");
  const inY = off(fans.into, e.to, "y");
  const inX = off(fans.into, e.to, "x");
  const port = (r: Rect, side: Side, d: number): Port =>
    portOn(r, side, d, horizontal);
  // A loop leaves and arrives on the sides the flow does not run through (an arc under or over the two).
  const ends = (
    outs: [Side, Side],
    ins: [Side, Side],
    offs: { out: [number, number]; in: [number, number] },
  ): [Port[], Port[]] => [
    [port(from, outs[0], offs.out[0]), port(from, outs[1], offs.out[1])],
    [port(to, ins[0], offs.in[0]), port(to, ins[1], offs.in[1])],
  ];
  const [src, dst] = portsOf(e.loop === true, horizontal, ends, {
    outX,
    outY,
    inX,
    inY,
  });
  const room =
    level === undefined
      ? { x: 0, y: 0, width: base.width, height: base.height }
      : grow(rectOf(base, level), -FRAME_CLEAR);
  const near = grow(
    {
      x: Math.min(from.x, to.x),
      y: Math.min(from.y, to.y),
      width: Math.abs(to.x - from.x) + Math.max(from.width, to.width),
      height: Math.abs(to.y - from.y) + Math.max(from.height, to.height),
    },
    240,
  );
  const obstacles = obstaclesFor(base, e.from, e.to, level, below);
  return (
    routeOrthogonal(
      src,
      dst,
      obstacles,
      intersection(room, near) ?? room,
      used,
      budget,
    ) ??
    routeOrthogonal(src, dst, obstacles, room, used, budget) ??
    cheapRoute(from, to, obstacles, horizontal)
  );
}

/** Routes every edge, shortest first; an edge without a route is left out. */
function routeAll(
  base: Base,
  edges: readonly CanvasEdge[],
  horizontal: boolean,
  kept?: Kept,
): Map<string, Pt[]> {
  const fans = {
    out: {
      edges: groupEdges(edges, (e) => e.from),
      other: (e: CanvasEdge) => e.to,
    },
    into: {
      edges: groupEdges(edges, (e) => e.to),
      other: (e: CanvasEdge) => e.from,
    },
  };
  const span = (e: CanvasEdge): number => {
    const p = rectOf(base, e.from);
    const q = rectOf(base, e.to);
    return Math.abs(q.x - p.x) + Math.abs(q.y - p.y);
  };
  const used = newUsed();
  const budget: { left: number; work?: number } = { left: ROUTE_BUDGET };
  if (kept?.work !== undefined) budget.work = kept.work;
  const routes = new Map<string, Pt[]>();
  for (const [id, r] of kept?.routes ?? []) {
    if (kept?.redo.has(id) === true) continue;
    routes.set(id, [...r.points]);
    markUsed(used, r.points);
  }
  const todo = edges.filter((e) => !routes.has(e.id));
  todo.sort((a, b) => span(a) - span(b));
  for (const e of todo) {
    const points = routeOne(base, e, fans, horizontal, used, budget);
    markUsed(used, points);
    routes.set(e.id, points);
  }
  return routes;
}

/** Where along a route a label may sit, from the middle outwards. */
const LABEL_STOPS = [
  0.5, 0.42, 0.58, 0.34, 0.66, 0.26, 0.74, 0.18, 0.82, 0.1, 0.9,
] as const;

const inside = (p: Pt, r: Rect): boolean =>
  p.x > r.x && p.x < r.x + r.width && p.y > r.y && p.y < r.y + r.height;

/** A route with the box it lies in, to leave the routes far from a label out of its count. */
interface RouteBox {
  id: string;
  points: readonly Pt[];
  box: Rect;
}

const boxOfRoute = (id: string, points: readonly Pt[]): RouteBox => {
  const xs = points.map((p) => p.x);
  const ys = points.map((p) => p.y);
  const x = Math.min(...xs);
  const y = Math.min(...ys);
  return {
    id,
    points,
    box: { x, y, width: Math.max(...xs) - x, height: Math.max(...ys) - y },
  };
};

/** What a label costs at `rect`: over a card, a header or another label (a lot), over another route, over a bend of its own route, or far from the middle. */
function labelScore(
  rect: Rect,
  t: number,
  own: RouteBox,
  ctx: { blockers: Rect[]; placed: Rect[]; routes: RouteBox[] },
): number {
  const padded = grow(rect, 2);
  const apart = grow(rect, 4);
  const crossings = ctx.routes
    .filter((r) => r.id !== own.id && overlaps(grow(r.box, 1), rect))
    .reduce((n, r) => n + hitsOf(r.points, [rect]), 0);
  const bends = own.points.slice(1, -1).filter((p) => inside(p, rect)).length;
  return (
    Math.abs(t - 0.5) * 10 +
    1000 * ctx.blockers.filter((r) => overlaps(padded, r)).length +
    1000 * ctx.placed.filter((r) => overlaps(apart, r)).length +
    8 * crossings +
    10 * bends
  );
}

/** Places each label on the free stretch of its own route, shortest routes first; the labels in `fixed` stay where they are. */
function placeLabels(
  base: Base,
  model: { edges: readonly CanvasEdge[] },
  routes: Map<string, Pt[]>,
  labelWidth: (text: string) => number,
  fixed: ReadonlyMap<string, Pt>,
): Map<string, Routed> {
  const blockers = [...base.abs].map(([id, r]) =>
    base.kids.has(id) ? { x: r.x, y: r.y, width: r.width, height: HEADER } : r,
  );
  const placed: Rect[] = [];
  const boxes = [...routes].map(([id, pts]) => boxOfRoute(id, pts));
  const result = new Map<string, Routed>();
  const textOf = (id: string): string =>
    model.edges.find((x) => x.id === id)?.label ?? "";
  const boxAt = (text: string, at: Pt): Rect => {
    const w = text === "" ? 0 : labelWidth(text);
    return {
      x: at.x - w / 2,
      y: at.y - LABEL_H / 2,
      width: w,
      height: LABEL_H,
    };
  };
  for (const [id, at] of fixed) {
    const text = textOf(id);
    if (text !== "") placed.push(boxAt(text, at));
    result.set(id, { points: routes.get(id) ?? [], label: at });
  }
  const ids = [...routes.keys()]
    .filter((id) => !fixed.has(id))
    .sort(
      (p, q) =>
        pathLength(routes.get(p) ?? []) - pathLength(routes.get(q) ?? []),
    );
  for (const id of ids) {
    const points = routes.get(id) ?? [];
    const own = boxOfRoute(id, points);
    const text = textOf(id);
    const scored = LABEL_STOPS.map((t) => {
      const at = pointAt(points, t);
      const score =
        text === ""
          ? Math.abs(t - 0.5)
          : labelScore(boxAt(text, at), t, own, {
              blockers,
              placed,
              routes: boxes,
            });
      return { at, score };
    }).sort((p, q) => p.score - q.score);
    const at = scored[0]?.at ?? pointAt(points, 0.5);
    if (text !== "") placed.push(boxAt(text, at));
    result.set(id, { points, label: at });
  }
  return result;
}

/**
 * Routes every edge around the cards and places its label on a free stretch of it. Edges that
 * share a node leave and arrive at different points of its side, and each route keeps off the
 * lanes of the earlier ones. An edge the router cannot place is left out (the canvas draws a
 * curve for it).
 */
export function routeEdges(
  base: Base,
  model: { edges: readonly CanvasEdge[] },
  orientation: Orientation,
  labelWidth: (text: string) => number,
  kept?: Kept,
): Map<string, Routed> {
  const edges = routableEdges(base, model);
  const routes = routeAll(base, edges, orientation === "horizontal", kept);
  const fixed = new Map<string, Pt>();
  for (const [id, r] of kept?.routes ?? []) {
    if (!kept?.redo.has(id) && routes.has(id)) fixed.set(id, r.label);
  }
  return placeLabels(base, model, routes, labelWidth, fixed);
}
