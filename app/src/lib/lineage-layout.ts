/**
 * The pixel layout of the lineage graph of a turn (`lineage-graph.ts` builds the model): columns
 * left to right, or rows top to bottom on a phone, with every edge routed around the cards.
 */
import type { CanvasLayout, Orientation, PlacedNode } from "@/lib/graph-canvas";
import { baseOfLayout, measureEpoch, routedLayout } from "@/lib/graph-layout";
import { MIN_W, NODE_H, nodeWidth } from "@/lib/graph-text";
import {
  COLUMNS,
  type Column,
  type GraphEdge,
  type GraphNode,
  type LineageGraph,
} from "@/lib/lineage-graph";

/** Width of a column with the gap after it, about: the order the edges appear in. */
export const COLUMN_PITCH = 220;
const GAP_SLOT = 12;
const GAP_ROW = 40;
/** Horizontal gap between columns, with and without an edge label; the minimum when short of room. */
const GAP_COL = 44;
const GAP_COL_LABEL = 96;
const GAP_MIN = 28;
const GAP_MIN_LABEL = 72;
const GAP_FAN = 64;
/** What a gap between two columns carries: nothing special, a label, or edges that fan into lanes. */
type GapKind = "plain" | "label" | "fan";
const GAP_PREF: Record<GapKind, number> = {
  plain: GAP_COL,
  label: GAP_COL_LABEL,
  fan: GAP_FAN,
};
const GAP_LEAST: Record<GapKind, number> = {
  plain: GAP_MIN,
  label: GAP_MIN_LABEL,
  fan: GAP_MIN,
};
/** Edges that share one end, from this many, are spread over lanes. */
const FAN_LANES = 3;
const MAX_W = 250;
const PHONE_PITCH = 100;

type Slots = Map<string, number>;

const meanSlot = (slot: Slots, ids: string[]): number =>
  ids.reduce((a, id) => a + (slot.get(id) ?? 0), 0) / Math.max(1, ids.length);

/**
 * Gives the nodes of one document their slots, from `cursor`; returns the next free slot. The
 * chunks (or the group) take the chunk column in order; versions and the source sit at the mean of
 * what is below them. The versions of a group each get a slot of their own, the group in the middle.
 */
function slotDocument(
  slot: Slots,
  kids: (id: string) => GraphNode[],
  source: GraphNode,
  from: number,
): number {
  let cursor = from;
  const below = kids(source.id);
  if (below.some((n) => n.column === "chunk")) {
    // Dense: the document points at its group (or chunk) directly.
    for (const n of below) slot.set(n.id, cursor++);
  } else {
    const group = below
      .flatMap((v) => kids(v.id))
      .find((n) => n.kind === "group");
    below.forEach((v, i) => {
      if (group) {
        slot.set(v.id, from + i);
        return;
      }
      const chunks = kids(v.id);
      for (const c of chunks) slot.set(c.id, cursor++);
      slot.set(
        v.id,
        meanSlot(
          slot,
          chunks.map((c) => c.id),
        ),
      );
    });
    if (group) {
      slot.set(group.id, from + (below.length - 1) / 2);
      cursor += below.length;
    }
  }
  slot.set(
    source.id,
    meanSlot(
      slot,
      below.map((n) => n.id),
    ),
  );
  return cursor;
}

/** Slot (position along the minor axis, in node units) of every node, and how many slots there are. */
function slotsOf(
  graph: LineageGraph,
  visible: number,
): { slot: Slots; count: number } {
  const slot: Slots = new Map();
  const kids = (id: string): GraphNode[] =>
    graph.edges
      .filter((e) => e.from === id)
      .flatMap((e) => graph.nodes.filter((n) => n.id === e.to));
  let cursor = 0;
  for (const s of graph.nodes.filter((n) => n.column === "source")) {
    cursor = slotDocument(slot, kids, s, cursor);
  }
  const span = Math.max(1, Math.min(cursor, visible)) - 1;
  const retrievals = graph.nodes.filter((n) => n.column === "retrieval");
  const step =
    retrievals.length > 1 ? Math.max(1, span / (retrievals.length - 1)) : 0;
  const start = span / 2 - (step * (retrievals.length - 1)) / 2;
  retrievals.forEach((n, i) => slot.set(n.id, start + i * step));
  slot.set("answer", span / 2);
  // Retrievals can start above the first slot when they are many: shift everything down.
  const min = Math.min(...slot.values());
  if (min < 0) for (const [k, v] of slot) slot.set(k, v - min);
  return { slot, count: Math.ceil(Math.max(0, ...slot.values()) + 1) };
}

/** Width of a column from its longest label, so a label of up to 24 characters is not cut. */
function columnWidth(nodes: GraphNode[]): number {
  const widths = nodes.map((n) =>
    nodeWidth(n.label, n.sub, {
      pad: 44 + (n.changedAfter ? 10 : 0) + (n.kind === "record" ? 18 : 0),
      max: MAX_W,
    }),
  );
  return Math.max(MIN_W, ...widths);
}

/** Widths and gaps of the columns for `room` pixels: gaps absorb the slack, then widths shrink. */
function fitColumns(
  widths: number[],
  kinds: GapKind[],
  room: number,
): { widths: number[]; gaps: number[] } {
  const gaps = kinds.map((k) => GAP_PREF[k]);
  const sum = (a: number[]): number => a.reduce((x, y) => x + y, 0);
  const slack = room - sum(widths) - sum(gaps);
  if (slack >= 0) {
    const extra = Math.min(80, slack / Math.max(1, gaps.length));
    return { widths, gaps: gaps.map((g) => g + extra) };
  }
  const tight = kinds.map((k) => GAP_LEAST[k]);
  const left = room - sum(tight);
  const scale = Math.min(1, left / sum(widths));
  return {
    widths: widths.map((w) => Math.max(MIN_W, Math.floor(w * scale))),
    gaps: tight,
  };
}

function placeGraph(
  graph: LineageGraph,
  orientation: Orientation,
  room: number,
): CanvasLayout<GraphNode, GraphEdge> {
  const present = COLUMNS.filter((c) =>
    graph.nodes.some((n) => n.column === c),
  );
  const columnIndex = new Map(present.map((c, i) => [c, i]));
  const phoneCapacity = Math.max(1, Math.floor(room / PHONE_PITCH));
  const { slot: slots, count } = slotsOf(
    graph,
    orientation === "vertical" ? phoneCapacity : Number.MAX_SAFE_INTEGER,
  );
  const columnOf = new Map(graph.nodes.map((n) => [n.id, n.column]));
  const labelled = (c: Column): boolean =>
    graph.edges.some((e) => e.label !== null && columnOf.get(e.from) === c);
  /** Edges that leave column `c` and share an end fan out into lanes of the gap: it gets the room of a labelled gap. */
  const crowded = (c: Column): boolean => {
    const ends = new Map<string, number>();
    for (const e of graph.edges) {
      if (columnOf.get(e.from) !== c) continue;
      for (const id of [e.from, e.to]) ends.set(id, (ends.get(id) ?? 0) + 1);
    }
    return [...ends.values()].some((n) => n >= FAN_LANES);
  };
  const kindOf = (c: Column): GapKind => {
    if (labelled(c)) return "label";
    return crowded(c) ? "fan" : "plain";
  };
  const placed: PlacedNode<GraphNode>[] = [];
  const put = (
    n: GraphNode,
    index: number,
    box: Pick<PlacedNode<GraphNode>, "x" | "y" | "width" | "height">,
  ): void => {
    placed.push({
      node: n,
      index,
      column: columnIndex.get(n.column) ?? 0,
      ...box,
    });
  };

  if (orientation === "horizontal") {
    const fit = fitColumns(
      present.map((c) =>
        columnWidth(graph.nodes.filter((n) => n.column === c)),
      ),
      present.slice(0, -1).map(kindOf),
      room,
    );
    const xs = fit.widths.map(
      (_, i) =>
        fit.widths.slice(0, i).reduce((a, b) => a + b, 0) +
        fit.gaps.slice(0, i).reduce((a, b) => a + b, 0),
    );
    graph.nodes.forEach((n, index) => {
      const col = columnIndex.get(n.column) ?? 0;
      put(n, index, {
        x: xs[col] ?? 0,
        y: (slots.get(n.id) ?? 0) * (NODE_H + GAP_SLOT),
        width: fit.widths[col] ?? MIN_W,
        height: NODE_H,
      });
    });
    const width = (xs.at(-1) ?? 0) + (fit.widths.at(-1) ?? 0);
    return finish(
      graph,
      placed,
      width,
      count * (NODE_H + GAP_SLOT) - GAP_SLOT,
      orientation,
    );
  }

  const pitch = Math.max(PHONE_PITCH, Math.floor(room / count));
  const rowGaps = present
    .slice(0, -1)
    .map((c) => (kindOf(c) === "label" ? GAP_ROW + 8 : GAP_ROW));
  const yOf = (i: number): number =>
    i * NODE_H + rowGaps.slice(0, i).reduce((a, b) => a + b, 0);
  const width = Math.max(room, count * pitch);
  const offset = (width - count * pitch) / 2;
  graph.nodes.forEach((n, index) => {
    put(n, index, {
      x: offset + (slots.get(n.id) ?? 0) * pitch,
      y: yOf(columnIndex.get(n.column) ?? 0),
      width: pitch - GAP_SLOT,
      height: NODE_H,
    });
  });
  const height = present.length * NODE_H + rowGaps.reduce((a, b) => a + b, 0);
  return finish(graph, placed, width, height, orientation);
}

const memo = new WeakMap<
  LineageGraph,
  Map<string, CanvasLayout<GraphNode, GraphEdge>>
>();
/** The room is rounded to this step. */
const QUANTUM = 24;

/**
 * Pixel layout. `horizontal`: columns left to right in `room` pixels, sized by their content.
 * `vertical` (phone): the columns become rows, source on top, answer at the bottom.
 * Kept per graph and size (rounded to a step, so a resize lays out once per step, not per frame).
 */
export function layoutGraph(
  graph: LineageGraph,
  orientation: Orientation,
  room: number,
): CanvasLayout<GraphNode, GraphEdge> {
  const qRoom = Math.max(QUANTUM, Math.floor(room / QUANTUM) * QUANTUM);
  const key = `${measureEpoch()}|${orientation}|${qRoom}`;
  const cache =
    memo.get(graph) ?? new Map<string, CanvasLayout<GraphNode, GraphEdge>>();
  memo.set(graph, cache);
  const known = cache.get(key);
  if (known !== undefined) return known;
  const layout = placeGraph(graph, orientation, qRoom);
  cache.set(key, layout);
  return layout;
}

/** The layout of the canvas: the boxes as placed and every edge routed around them. */
function finish(
  graph: LineageGraph,
  placed: PlacedNode<GraphNode>[],
  width: number,
  height: number,
  orientation: Orientation,
): CanvasLayout<GraphNode, GraphEdge> {
  const base = baseOfLayout({ width, height }, placed);
  return routedLayout(base, placed, graph.edges, orientation, COLUMN_PITCH);
}
