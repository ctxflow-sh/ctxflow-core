/**
 * Automatic layout of a graph whose nodes may sit inside container nodes, to any depth. It places
 * the nodes in pixels for the graph canvas (`FlowCanvas.vue`); the owner merges the boxes with its
 * own model. Each container is laid out on its own, from the innermost out, and then is a box of
 * fixed size in the level above (so a container never overlaps its neighbours and always has
 * room for its header). An edge that crosses containers is drawn at every level between the
 * ancestors of its two ends that share a parent.
 */
import dagre from "@dagrejs/dagre";
import type { Orientation } from "@/lib/graph-canvas";

/** What the layout needs of a node. A container has no size of its own: its children give it. */
export interface LayoutNode {
  id: string;
  /** Id of the container this node sits in; none at the top level. */
  parent?: string;
  /** Size of a node that holds no others; the default of the options when left out. */
  width?: number;
  height?: number;
}

export interface LayoutEdge {
  from: string;
  to: string;
}

export interface LayoutOptions {
  /** Direction of the flow. Default horizontal (left to right). */
  orientation?: Orientation;
  /** Size of a node with no `width` or `height`. Default 160 x 48. */
  nodeWidth?: number;
  nodeHeight?: number;
  /** Space between two nodes of the same rank, and between ranks. Default 24 and 48. */
  nodeGap?: number;
  rankGap?: number;
  /** Space between a container and its children. Default 16. */
  padding?: number;
  /** Extra space at the top of a container, for its title. Default 28. */
  header?: number;
  /**
   * Widest the whole graph may be, in pixels (horizontal flow only; default no limit). A level that
   * would come out wider, after the frames of the containers around it, is folded: its ranks are
   * cut into rows of about equal width, the first row left to right, the next one below it, again
   * left to right (a plain wrap, never a reversed row). A rank is never split, and a container is
   * one box in the rows of its parent. Each level folds on its own.
   */
  wrap?: number;
  /** Space between two rows of a folded level. Default 40. */
  rowGap?: number;
  /** How a fold fills its rows: `balanced` (default) cuts rows of about equal width; `full` fills each row up to the limit before it starts the next (fewer rows, an uneven last one). */
  fill?: "balanced" | "full";
}

/** The box of a node: `x` and `y` are relative to its container (to the canvas at the top level). */
export interface LayoutBox {
  id: string;
  parent?: string;
  x: number;
  y: number;
  width: number;
  height: number;
  /** Row of a folded level the box sits in (0 when the level is not folded), and the top of that row, in the same coordinates as `y`. */
  row: number;
  rowTop: number;
}

export interface Layout {
  /** Size of the whole graph. */
  width: number;
  height: number;
  /** Every node; containers come before their children. */
  boxes: LayoutBox[];
}

interface Size {
  width: number;
  height: number;
}

type Resolved = Required<LayoutOptions>;

interface Placed {
  id: string;
  x: number;
  y: number;
  width: number;
  height: number;
}

/**
 * Folds nodes placed left to right into rows no wider than `limit` (see `LayoutOptions.wrap`):
 * ranks are the columns of equal centre; they are cut into the fewest rows, balanced so that no
 * row is much longer than the others. Null when the nodes already fit.
 */
function foldRows(
  placed: readonly Placed[],
  limit: number,
  rowGap: number,
  fill: "balanced" | "full",
): {
  width: number;
  height: number;
  at: Map<string, { x: number; y: number; row: number; rowTop: number }>;
} | null {
  const sorted = [...placed].sort(
    (a, b) => a.x + a.width / 2 - (b.x + b.width / 2),
  );
  const ranks: Placed[][] = [];
  let last = -Infinity;
  for (const n of sorted) {
    const centre = n.x + n.width / 2;
    if (centre - last > 0.5) ranks.push([]);
    ranks.at(-1)?.push(n);
    last = centre;
  }
  const left = (r: Placed[]): number => Math.min(...r.map((n) => n.x));
  const right = (r: Placed[]): number =>
    Math.max(...r.map((n) => n.x + n.width));
  const first = ranks[0];
  const end = ranks.at(-1);
  if (first === undefined || end === undefined) return null;
  const total = right(end) - left(first);
  if (total <= limit) return null;
  const widest = Math.max(...ranks.map((r) => right(r) - left(r)));
  const rowCount = Math.ceil(total / Math.max(limit, 1));
  const cap =
    fill === "full"
      ? Math.max(widest, limit)
      : Math.max(widest, Math.min(limit, (total / rowCount) * 1.1));
  const rows: Placed[][][] = [];
  for (const rank of ranks) {
    const row = rows.at(-1);
    const start = row?.[0];
    if (
      row !== undefined &&
      start !== undefined &&
      right(rank) - left(start) <= cap
    ) {
      row.push(rank);
    } else {
      rows.push([rank]);
    }
  }
  const at = new Map<
    string,
    { x: number; y: number; row: number; rowTop: number }
  >();
  let top = 0;
  let width = 0;
  rows.forEach((row, index) => {
    const nodes = row.flat();
    const x0 = left(row[0] ?? []);
    const y0 = Math.min(...nodes.map((n) => n.y));
    const bottom = Math.max(...nodes.map((n) => n.y + n.height));
    for (const n of nodes) {
      at.set(n.id, { x: n.x - x0, y: top + n.y - y0, row: index, rowTop: top });
    }
    width = Math.max(width, right(row.at(-1) ?? []) - x0);
    top += bottom - y0 + rowGap;
  });
  return { width, height: top - rowGap, at };
}

const DEFAULTS: Resolved = {
  orientation: "horizontal",
  nodeWidth: 160,
  nodeHeight: 48,
  nodeGap: 24,
  rankGap: 48,
  padding: 16,
  header: 28,
  wrap: Infinity,
  rowGap: 40,
  fill: "balanced",
};

/** Every node must reach the top level by its parents: a cycle (or a node that is its own parent) would leave its nodes out of every level. */
function assertNoCycles(
  nodes: readonly LayoutNode[],
  byId: ReadonlyMap<string, LayoutNode>,
): void {
  for (const n of nodes) {
    const seen = new Set<string>([n.id]);
    for (let p = n.parent; p !== undefined; p = byId.get(p)?.parent) {
      if (seen.has(p)) throw new Error(`Node ${n.id} is its own ancestor`);
      seen.add(p);
    }
  }
}

/** Checks the input and indexes it: the nodes by id and by container. Throws on the faults `autoLayout` lists. */
function index(
  nodes: readonly LayoutNode[],
  edges: readonly LayoutEdge[],
): {
  byId: Map<string, LayoutNode>;
  children: Map<string | undefined, LayoutNode[]>;
} {
  const byId = new Map<string, LayoutNode>();
  for (const n of nodes) {
    if (byId.has(n.id)) throw new Error(`Duplicate node id ${n.id}`);
    byId.set(n.id, n);
  }
  const children = new Map<string | undefined, LayoutNode[]>();
  for (const n of nodes) {
    if (n.parent !== undefined && !byId.has(n.parent)) {
      throw new Error(`Node ${n.id} has an unknown parent ${n.parent}`);
    }
    children.set(n.parent, [...(children.get(n.parent) ?? []), n]);
  }
  for (const e of edges) {
    if (!byId.has(e.from) || !byId.has(e.to)) {
      throw new Error(`Edge ${e.from} -> ${e.to} has an unknown end`);
    }
  }
  assertNoCycles(nodes, byId);
  return { byId, children };
}

/** The ranked level of a container: where dagre puts its children, and the size they take. */
interface Ranked {
  placed: Placed[];
  width: number;
  height: number;
}

/** Ranked levels kept by their input: a fold that changes only the container above leaves the level below as it was, so trying many folds ranks each level once. */
const rankCache = new Map<string, Ranked>();
const RANK_CACHE_MAX = 64;

/** Ranks the `nodes` of one level with dagre (sizes given), along `edges`. */
function rankLevel(
  nodes: readonly Pick<Placed, "id" | "width" | "height">[],
  edges: readonly LayoutEdge[],
  o: Resolved,
): Ranked {
  const key = [
    o.orientation,
    o.nodeGap,
    o.rankGap,
    nodes.map((n) => `${n.id}:${n.width}x${n.height}`).join(","),
    edges.map((e) => `${e.from}>${e.to}`).join(","),
  ].join("|");
  const known = rankCache.get(key);
  if (known !== undefined) return known;
  const g = new dagre.graphlib.Graph();
  g.setGraph({
    rankdir: o.orientation === "horizontal" ? "LR" : "TB",
    nodesep: o.nodeGap,
    ranksep: o.rankGap,
    marginx: 0,
    marginy: 0,
  });
  g.setDefaultEdgeLabel(() => ({}));
  for (const n of nodes) g.setNode(n.id, { width: n.width, height: n.height });
  for (const e of edges) g.setEdge(e.from, e.to);
  dagre.layout(g);
  const placed: Placed[] = nodes.map((n) => {
    const { x, y, width, height } = g.node(n.id);
    return { id: n.id, x: x - width / 2, y: y - height / 2, width, height };
  });
  const { width = 0, height = 0 } = g.graph();
  const ranked = { placed, width, height };
  if (rankCache.size >= RANK_CACHE_MAX) {
    const oldest = rankCache.keys().next().value;
    if (oldest !== undefined) rankCache.delete(oldest);
  }
  rankCache.set(key, ranked);
  return ranked;
}

/**
 * Places `nodes` and routes `edges` between them. No nodes: an empty 0 x 0 layout. Throws on a
 * duplicate id, a `parent` that is not a node, a node that is its own ancestor, and an edge to an
 * id that is not a node.
 */
export function autoLayout(
  nodes: readonly LayoutNode[],
  edges: readonly LayoutEdge[],
  options: LayoutOptions = {},
): Layout {
  const o: Resolved = { ...DEFAULTS, ...options };
  if (nodes.length === 0) return { width: 0, height: 0, boxes: [] };
  const { byId, children } = index(nodes, edges);

  /** The chain of ancestors of a node, from the top level down to the node itself. */
  const chain = (id: string): string[] => {
    const up: string[] = [];
    for (
      let cur: string | undefined = id;
      cur !== undefined;
      cur = byId.get(cur)?.parent
    ) {
      up.push(cur);
    }
    return up.reverse();
  };
  /** The edges of one level: both ends lifted to the nodes that share the container `level`. */
  const levelEdges = new Map<string | undefined, Map<string, LayoutEdge>>();
  for (const e of edges) {
    const a = chain(e.from);
    const b = chain(e.to);
    let depth = 0;
    while (depth < a.length && depth < b.length && a[depth] === b[depth]) {
      depth++;
    }
    const from = a[depth];
    const to = b[depth];
    // One end holds the other (a container and its own child): it has no place at any level.
    if (from === undefined || to === undefined) continue;
    const level = depth === 0 ? undefined : a[depth - 1];
    const map = levelEdges.get(level) ?? new Map<string, LayoutEdge>();
    map.set(`${from}\0${to}`, { from, to });
    levelEdges.set(level, map);
  }

  const sizes = new Map<string, Size>();
  const offsets = new Map<string, { x: number; y: number }>();
  const bands = new Map<string, { row: number; rowTop: number }>();
  /** Lays out the children of `level`; returns the size of the area they take. */
  const place = (level: string | undefined): Size => {
    const kids = children.get(level) ?? [];
    const sized = kids.map((k) => ({ k, size: sizeOf(k) }));
    const levelEdgeList = [...(levelEdges.get(level)?.values() ?? [])];
    const { placed, width, height } = rankLevel(
      sized.map(({ k, size }) => ({ id: k.id, ...size })),
      levelEdgeList,
      o,
    );
    for (const n of placed) {
      offsets.set(n.id, { x: n.x, y: n.y });
      bands.set(n.id, { row: 0, rowTop: n.y });
    }
    // The frames of the containers around this level take room from the limit.
    const depth = level === undefined ? 0 : chain(level).length;
    const folded =
      o.orientation === "horizontal" && Number.isFinite(o.wrap)
        ? foldRows(placed, o.wrap - 2 * o.padding * depth, o.rowGap, o.fill)
        : null;
    if (folded === null) return { width, height };
    for (const [id, p] of folded.at) {
      offsets.set(id, { x: p.x, y: p.y });
      bands.set(id, { row: p.row, rowTop: p.rowTop });
    }
    return { width: folded.width, height: folded.height };
  };
  /** The size of a node: its own, or for a container the room of its children and its frame. */
  const sizeOf = (n: LayoutNode): Size => {
    const cached = sizes.get(n.id);
    if (cached !== undefined) return cached;
    let size: Size;
    if ((children.get(n.id) ?? []).length === 0) {
      size = {
        width: n.width ?? o.nodeWidth,
        height: n.height ?? o.nodeHeight,
      };
    } else {
      const inner = place(n.id);
      size = {
        width: inner.width + 2 * o.padding,
        height: inner.height + 2 * o.padding + o.header,
      };
    }
    sizes.set(n.id, size);
    return size;
  };

  const root = place(undefined);
  const boxes: LayoutBox[] = [];
  const emit = (level: string | undefined): void => {
    for (const k of children.get(level) ?? []) {
      const at = offsets.get(k.id) ?? { x: 0, y: 0 };
      const size = sizeOf(k);
      const isContainer = (children.get(k.id) ?? []).length > 0;
      const band = bands.get(k.id) ?? { row: 0, rowTop: at.y };
      // Children sit inside the frame of their container: padding and header.
      const dx = level === undefined ? 0 : o.padding;
      const dy = level === undefined ? 0 : o.padding + o.header;
      boxes.push({
        id: k.id,
        ...(level === undefined ? {} : { parent: level }),
        x: at.x + dx,
        y: at.y + dy,
        ...size,
        row: band.row,
        rowTop: band.rowTop + dy,
      });
      if (isContainer) emit(k.id);
    }
  };
  emit(undefined);
  return { width: root.width, height: root.height, boxes };
}
