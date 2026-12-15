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
}

/** The box of a node: `x` and `y` are relative to its container (to the canvas at the top level). */
export interface LayoutBox {
  id: string;
  parent?: string;
  x: number;
  y: number;
  width: number;
  height: number;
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

const DEFAULTS: Resolved = {
  orientation: "horizontal",
  nodeWidth: 160,
  nodeHeight: 48,
  nodeGap: 24,
  rankGap: 48,
  padding: 16,
  header: 28,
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
  /** Lays out the children of `level`; returns the size of the area they take. */
  const place = (level: string | undefined): Size => {
    const kids = children.get(level) ?? [];
    const g = new dagre.graphlib.Graph();
    g.setGraph({
      rankdir: o.orientation === "horizontal" ? "LR" : "TB",
      nodesep: o.nodeGap,
      ranksep: o.rankGap,
      marginx: 0,
      marginy: 0,
    });
    g.setDefaultEdgeLabel(() => ({}));
    for (const k of kids) {
      const size = sizeOf(k);
      g.setNode(k.id, { width: size.width, height: size.height });
    }
    for (const e of levelEdges.get(level)?.values() ?? []) {
      g.setEdge(e.from, e.to);
    }
    dagre.layout(g);
    for (const k of kids) {
      const { x, y, width, height } = g.node(k.id);
      offsets.set(k.id, { x: x - width / 2, y: y - height / 2 });
    }
    const { width = 0, height = 0 } = g.graph();
    return { width, height };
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
      boxes.push({
        id: k.id,
        ...(level === undefined ? {} : { parent: level }),
        // Children sit inside the frame of their container: padding and header.
        x: at.x + (level === undefined ? 0 : o.padding),
        y: at.y + (level === undefined ? 0 : o.padding + o.header),
        ...size,
      });
      if (isContainer) emit(k.id);
    }
  };
  emit(undefined);
  return { width: root.width, height: root.height, boxes };
}
