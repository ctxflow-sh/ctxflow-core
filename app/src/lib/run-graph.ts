/**
 * Projection of the step graph of a pipeline run (`PipelineRunGraph`) into what the canvas draws:
 * one node per step name (containers hold their child steps) and one edge per API edge. Laid out
 * left to right by `autoLayout`, folded into rows to fit the canvas, with every edge routed around
 * the cards (top to bottom and curved on a phone). Pure; the page owns the data and the state.
 */
import type {
  ArtifactCount,
  PipelineRunGraph,
  RunGraphEdge,
  RunGraphNode,
} from "#shared/pipelines";
import { autoLayout, type LayoutBox, type LayoutNode } from "@/lib/auto-layout";
import {
  FILL_INSETS,
  roundedPath,
  type CanvasEdge,
  type CanvasLayout,
  type CanvasNode,
  type Orientation,
  type PlacedEdge,
  type PlacedNode,
} from "@/lib/graph-canvas";
import {
  markUsed,
  newUsed,
  routeOrthogonal,
  type Port,
  type UsedSegments,
  type Pt,
  type Rect,
} from "@/lib/orthogonal-route";

/** Height of a step card; its width follows its name, within these bounds. */
const STEP_H = 50;
const STEP_MIN_W = 140;
const STEP_MAX_W = 250;
/** Chips an expanded edge shows before its "more" chip. */
export const EXPAND_MAX = 8;
/** Space between two cards of a rank, between a box and its steps, and the title row of a box. */
const NODE_GAP = 14;
const PAD = 18;
const HEADER = 28;
/** Space between two rows of a folded level. */
const ROW_GAP = 46;
/** Space between two ranks: wide enough for the label of the widest edge, within these bounds. */
const RANK_MIN = 80;
const RANK_MAX = 140;
/** Radius of the corners of a route. */
const ROUTE_RADIUS = 10;
/** Height of an edge label (`text-[13px]` with its padding). */
const LABEL_H = 24;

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
  headShare = 0.4,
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
  return {
    nodes,
    edges,
    dataEdges,
    orderOnly: !graph.edges.some((e) => e.kind === "data"),
  };
}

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

interface Base {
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

// ---- routing

const rectOf = (base: Base, id: string): Rect =>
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

interface Routed {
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
  edges: readonly RunEdge[],
  end: (e: RunEdge) => string,
): Map<string, RunEdge[]> {
  const groups = new Map<string, RunEdge[]>();
  for (const e of edges) groups.set(end(e), [...(groups.get(end(e)) ?? []), e]);
  return groups;
}

/** Edges that do not join a container with something inside it. */
function routableEdges(base: Base, model: RunModel): RunEdge[] {
  return model.edges.filter(
    (e) =>
      !base.chain(e.from).includes(e.to) && !base.chain(e.to).includes(e.from),
  );
}

/** The edges that use a side of a node, and the node they come from or go to. */
interface Fan {
  edges: Map<string, RunEdge[]>;
  other: (e: RunEdge) => string;
}

/** Where along a side of `node` the edge `e` leaves or arrives: the edges that use the side are spread over it, in the order of their other ends, so lines do not meet at the node. */
function offsetOf(
  base: Base,
  fan: Fan,
  node: string,
  e: RunEdge,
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
  e: RunEdge,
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
function hitsOf(points: readonly Pt[], obstacles: readonly Rect[]): number {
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

/** The route of one edge: searched around the cards while the budget lasts, else the cheap one. */
function routeOne(
  base: Base,
  e: RunEdge,
  fans: { out: Fan; into: Fan },
  horizontal: boolean,
  used: UsedSegments,
  budget: { left: number },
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
  const src = horizontal
    ? [port(from, "right", outY), port(from, "bottom", outX)]
    : [port(from, "bottom", outX), port(from, "right", outY)];
  const dst = horizontal
    ? [port(to, "left", inY), port(to, "top", inX)]
    : [port(to, "top", inX), port(to, "left", inY)];
  const whole: Rect = { x: 0, y: 0, width: base.width, height: base.height };
  const room =
    level === undefined ? whole : grow(rectOf(base, level), -FRAME_CLEAR);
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
  edges: readonly RunEdge[],
  horizontal: boolean,
): Map<string, Pt[]> {
  const fans = {
    out: {
      edges: groupEdges(edges, (e) => e.from),
      other: (e: RunEdge) => e.to,
    },
    into: {
      edges: groupEdges(edges, (e) => e.to),
      other: (e: RunEdge) => e.from,
    },
  };
  const span = (e: RunEdge): number => {
    const p = rectOf(base, e.from);
    const q = rectOf(base, e.to);
    return Math.abs(q.x - p.x) + Math.abs(q.y - p.y);
  };
  const used = newUsed();
  const budget = { left: ROUTE_BUDGET };
  const routes = new Map<string, Pt[]>();
  for (const e of [...edges].sort((a, b) => span(a) - span(b))) {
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

/** Places each label on the free stretch of its own route, shortest routes first. */
function placeLabels(
  base: Base,
  model: RunModel,
  routes: Map<string, Pt[]>,
): Map<string, Routed> {
  const blockers = [...base.abs].map(([id, r]) =>
    base.kids.has(id) ? { x: r.x, y: r.y, width: r.width, height: HEADER } : r,
  );
  const placed: Rect[] = [];
  const boxes = [...routes].map(([id, pts]) => boxOfRoute(id, pts));
  const result = new Map<string, Routed>();
  const ids = [...routes.keys()].sort(
    (p, q) => pathLength(routes.get(p) ?? []) - pathLength(routes.get(q) ?? []),
  );
  for (const id of ids) {
    const points = routes.get(id) ?? [];
    const own = boxOfRoute(id, points);
    const text = model.edges.find((x) => x.id === id)?.label ?? "";
    const w = text === "" ? 0 : labelWidth(text);
    const boxAt = (at: Pt): Rect => ({
      x: at.x - w / 2,
      y: at.y - LABEL_H / 2,
      width: w,
      height: LABEL_H,
    });
    const scored = LABEL_STOPS.map((t) => {
      const at = pointAt(points, t);
      const score =
        text === ""
          ? Math.abs(t - 0.5)
          : labelScore(boxAt(at), t, own, { blockers, placed, routes: boxes });
      return { at, score };
    }).sort((p, q) => p.score - q.score);
    const at = scored[0]?.at ?? pointAt(points, 0.5);
    if (text !== "") placed.push(boxAt(at));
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
function routeEdges(
  base: Base,
  model: RunModel,
  orientation: Orientation,
): Map<string, Routed> {
  const edges = routableEdges(base, model);
  return placeLabels(
    base,
    model,
    routeAll(base, edges, orientation === "horizontal"),
  );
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
  const routes = routeEdges(base, model, orientation);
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
  const byTime = (a: string, b: string): number =>
    rank(a) - rank(b) || a.localeCompare(b);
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
    for (const a of up.get(id) ?? []) nodes.add(a);
  }
  return { nodes, edges: new Set(path.edges) };
}
