/**
 * Lineage graph of a turn (spec 5-4): Source → Version served → Chunk → Retrieval → Answer. A pure
 * projection of the calls of the turn (`callRows`), so every label and state is the one of the
 * chunk rows: the graph never composes a name or a state itself. `layoutGraph` turns the model
 * into pixels for either orientation. Nodes and edges are identified by id (`source_id`,
 * `item_ref`); the name is only the visible label.
 */
import { DECLARED_SOURCE_ID, type TurnDetail } from "#shared/agent-read";
import type { C6State } from "#shared/lineage";
import { formatMs, nowVersion, sourceMoved } from "@/lib/turn-view";
import type { CallRow, ChunkRow } from "@/lib/turn-view";

export type NodeKind =
  "source" | "version" | "chunk" | "retrieval" | "answer" | "group";
export type NodeState = C6State | "not_measured" | "failed";

/** Columns from the source to the answer. */
export const COLUMNS = [
  "source",
  "version",
  "chunk",
  "retrieval",
  "answer",
] as const;
type Column = (typeof COLUMNS)[number];

/** A chunk-level view paints at most this many nodes (spec 5-4, "Escala"). */
export const MAX_NODES = 40;
/** Above this many chunks the chunks of each document are grouped. */
export const GROUP_ABOVE = 24;
/** The longest label of a node; longer ones are cut with an ellipsis. */
export const MAX_LABEL = 24;

export interface GraphNode {
  id: string;
  kind: NodeKind;
  state: NodeState;
  column: Column;
  /** One line, at most `MAX_LABEL` characters. */
  label: string;
  /** Second line (state word, tokens, index); null when none. */
  sub: string | null;
  /** Full text for the tooltip; carries the id. */
  title: string;
  /** Accessible name. */
  aria: string;
  /** Chunk nodes: the `item_ref`, the key of the row in the list. */
  ref: string | null;
  /** Source and group nodes of a groupable document: the key to expand or collapse. */
  toggles: string | null;
  expanded: boolean;
  /** The source of the node is unknown: its edges are dotted. */
  dotted: boolean;
  /** The source of the chunk changed after the retrieval but the verdict stayed current. */
  changedAfter: boolean;
  /** The chunk's source was deleted (a stale chunk). */
  deleted: boolean;
}

export interface GraphEdge {
  id: string;
  from: string;
  to: string;
  /** "now v2" on the edge Source → Version when the source moved. */
  label: string | null;
  dotted: boolean;
  tone: "neutral" | "attention" | "failed";
}

export interface LineageGraph {
  nodes: GraphNode[];
  edges: GraphEdge[];
  /** Chunks of the turn and chunks left out by the node budget. */
  chunks: number;
  hiddenChunks: number;
  hiddenDocuments: number;
  /** "3 chunks, 1 stale, 1 unknown": the text of the group and of the toggle. */
  summary: string;
  /** Some chunk is stale or ambiguous: the graph opens by itself on desktop. */
  attention: boolean;
}

export interface GraphOptions {
  /** Phone: the chunks of a document with two or more are grouped. */
  compact: boolean;
  /** Documents (source keys) the reader opened. */
  expanded: ReadonlySet<string>;
}

const SEVERITY: Record<C6State, number> = {
  current: 0,
  unknown: 1,
  ambiguous: 2,
  stale: 3,
};

/** The worst state of a set: stale > ambiguous > unknown > current. */
export function worstState(states: readonly C6State[]): C6State {
  return states.reduce<C6State>(
    (w, s) => (SEVERITY[s] > SEVERITY[w] ? s : w),
    "current",
  );
}

/** Cut at `MAX_LABEL` characters with an ellipsis. */
export function cut(text: string): string {
  return text.length <= MAX_LABEL ? text : `${text.slice(0, MAX_LABEL - 1)}…`;
}

/** One word for a chunk state, as the node says it. */
function stateWord(state: C6State, deleted: boolean): string {
  if (state === "stale") return deleted ? "deleted" : "stale";
  if (state === "ambiguous") return "unclear";
  return state;
}

interface ChunkEntry {
  row: ChunkRow;
  /** Ids of the retrieval calls that delivered it. */
  calls: number[];
  sourceKey: string;
  versionKey: string;
  deleted: boolean;
  moved: boolean;
}

interface VersionEntry {
  key: string;
  chunks: ChunkEntry[];
}
interface SourceEntry {
  key: string;
  versions: VersionEntry[];
  chunks: ChunkEntry[];
}

function sourceKeyOf(r: ChunkRow): string {
  return r.item.declaredC1?.[DECLARED_SOURCE_ID] || "";
}

/** One entry per `item_ref`, in the order of first appearance. */
function chunkEntries(retrievals: CallRow[]): ChunkEntry[] {
  const byRef = new Map<string, ChunkEntry>();
  for (const call of retrievals) {
    for (const row of call.chunks) {
      const seen = byRef.get(row.item.ref);
      if (seen) {
        seen.calls.push(call.id);
        continue;
      }
      const l = row.item.lineage;
      byRef.set(row.item.ref, {
        row,
        calls: [call.id],
        sourceKey: sourceKeyOf(row),
        versionKey: row.versionRaw ?? "",
        deleted:
          l.sourceState === "stale" &&
          (l.sourceReasonCode === "source_deleted" ||
            l.latest?.deleted === true),
        moved: sourceMoved(row),
      });
    }
  }
  return [...byRef.values()];
}

/** Sources by first rank, their versions by first rank, chunks by rank inside each version. */
function sourcesOf(entries: ChunkEntry[]): SourceEntry[] {
  const sources = new Map<string, SourceEntry>();
  for (const e of entries) {
    let s = sources.get(e.sourceKey);
    if (!s) {
      s = { key: e.sourceKey, versions: [], chunks: [] };
      sources.set(e.sourceKey, s);
    }
    let v = s.versions.find((x) => x.key === e.versionKey);
    if (!v) {
      v = { key: e.versionKey, chunks: [] };
      s.versions.push(v);
    }
    v.chunks.push(e);
    s.chunks.push(e);
  }
  for (const s of sources.values()) {
    s.chunks = s.versions.flatMap((v) => v.chunks);
  }
  return [...sources.values()];
}

function counts(states: readonly C6State[]): string {
  const n = new Map<C6State, number>();
  for (const s of states) n.set(s, (n.get(s) ?? 0) + 1);
  return (["stale", "ambiguous", "unknown", "current"] as const)
    .filter((s) => n.has(s))
    .map((s) => `${n.get(s)} ${s === "ambiguous" ? "unclear" : s}`)
    .join(", ");
}

/** "3 chunks, 1 stale, 1 unknown" (the states other than current), plus failed calls. */
function summaryOf(entries: ChunkEntry[], failedCalls: number): string {
  const parts = [
    `${entries.length} ${entries.length === 1 ? "chunk" : "chunks"}`,
  ];
  for (const s of ["stale", "ambiguous", "unknown"] as const) {
    const n = entries.filter(
      (e) => e.row.item.lineage.sourceState === s,
    ).length;
    if (n > 0) parts.push(`${n} ${s === "ambiguous" ? "unclear" : s}`);
  }
  if (failedCalls > 0) parts.push(`${failedCalls} failed`);
  return parts.join(", ");
}

/** A node with the fields most kinds leave empty already set. */
function makeNode(
  n: Pick<GraphNode, "id" | "kind" | "state" | "column" | "label" | "title"> &
    Partial<GraphNode>,
): GraphNode {
  return {
    sub: null,
    aria: n.title,
    ref: null,
    toggles: null,
    expanded: false,
    dotted: false,
    changedAfter: false,
    deleted: false,
    ...n,
  };
}

const plural = (n: number, one: string, many: string): string =>
  `${n} ${n === 1 ? one : many}`;

/** The sentence of the source state of a chunk, for its accessible name. */
function sourceSentence(e: ChunkEntry): string {
  const state = e.row.item.lineage.sourceState;
  if (state === "stale") {
    if (e.deleted) return "source deleted";
    const now = nowVersion(e.row.item.lineage);
    return now === null ? "source changed" : `source changed, now ${now}`;
  }
  if (state === "ambiguous") return "source unclear";
  if (state === "unknown") return "source state not known";
  return "source current";
}

function chunkNode(e: ChunkEntry): GraphNode {
  const r = e.row;
  const state = r.item.lineage.sourceState;
  const name = [r.document, r.ordinal, r.version]
    .filter((x) => x !== null)
    .join(" ");
  const changedAfter = state === "current" && e.moved;
  const detail = [
    sourceSentence(e),
    changedAfter ? "changed after the retrieval" : null,
  ].filter((x) => x !== null);
  return makeNode({
    id: `chunk:${r.item.ref}`,
    kind: "chunk",
    state,
    column: "chunk",
    label: cut(r.ordinal ?? r.document),
    sub: `#${r.item.rank} · ${stateWord(state, e.deleted)}`,
    title: `${name} · ${r.item.ref}`,
    aria: `${name}, rank ${r.item.rank}, ${detail.join(", ")}`,
    ref: r.item.ref,
    dotted: e.sourceKey === "",
    changedAfter,
    deleted: e.deleted,
  });
}

/** What the edge Source → Version says: "now v2", "deleted" or "changed"; null when nothing moved. */
function movedLabel(v: VersionEntry): string | null {
  if (v.chunks.some((c) => c.deleted)) return "deleted";
  const moved = v.chunks.find((c) => c.moved);
  if (moved === undefined) return null;
  const now = nowVersion(moved.row.item.lineage);
  return now === null ? "changed" : `now ${now}`;
}

/** Accumulates nodes and edges while the sources of the turn are laid out. */
class Collector {
  nodes: GraphNode[] = [];
  edges: GraphEdge[] = [];
  edge(
    from: string,
    to: string,
    extra: Partial<Pick<GraphEdge, "label" | "dotted" | "tone">> = {},
  ): void {
    this.edges.push({
      id: `${from}>${to}`,
      from,
      to,
      label: null,
      dotted: false,
      tone: "neutral",
      ...extra,
    });
  }
}

/** The node of one version served from a source. */
function versionNode(
  v: VersionEntry,
  s: SourceEntry,
  name: string,
  moved: string | null,
): GraphNode | null {
  const first = v.chunks[0];
  if (first === undefined) return null;
  const unknownDoc = s.key === "";
  const label = first.row.servedVersion;
  const indexes = [
    ...new Set(v.chunks.flatMap((c) => c.row.item.lineage.indexNames)),
  ].join(", ");
  const aria = [
    `Version ${label} of ${name}`,
    moved,
    indexes === "" ? null : `index ${indexes}`,
  ].filter((x) => x !== null);
  const states = v.chunks.map((c) => c.row.item.lineage.sourceState);
  return makeNode({
    id: `version:${s.key}:${v.key}`,
    kind: "version",
    state: unknownDoc ? "unknown" : worstState(states),
    column: "version",
    label: cut(label),
    sub: indexes === "" ? null : cut(indexes),
    title: v.key === "" ? label : `${label} · ${v.key}`,
    aria: aria.join(", "),
    dotted: unknownDoc,
    deleted: v.chunks.some((c) => c.deleted),
  });
}

/** The version nodes of a source with their edges, and the edges down to its chunks or its group. */
function addVersions(
  out: Collector,
  s: SourceEntry,
  name: string,
  group: string | null,
): void {
  const unknownDoc = s.key === "";
  for (const v of s.versions) {
    const moved = movedLabel(v);
    const node = versionNode(v, s, name, moved);
    if (node === null) continue;
    out.nodes.push(node);
    out.edge(`source:${s.key}`, node.id, {
      label: moved,
      dotted: unknownDoc,
      tone: moved === null ? "neutral" : "attention",
    });
    const below =
      group === null ? v.chunks.map((c) => `chunk:${c.row.item.ref}`) : [group];
    for (const to of below) out.edge(node.id, to, { dotted: unknownDoc });
  }
}

/** One document: its source node, versions and either its chunks or one group node. */
function addSource(
  out: Collector,
  s: SourceEntry,
  asGroup: boolean,
  toggleable: boolean,
): void {
  const states = s.chunks.map((c) => c.row.item.lineage.sourceState);
  const unknownDoc = s.key === "";
  const name = s.chunks[0]?.row.document ?? "Unknown document";
  const open = toggleable && !asGroup;
  const groupId = `group:${s.key}`;
  out.nodes.push(
    makeNode({
      id: `source:${s.key}`,
      kind: "source",
      state: unknownDoc ? "unknown" : worstState(states),
      column: "source",
      label: cut(name),
      title: unknownDoc ? name : `${name} · ${s.key}`,
      aria: `Document ${name}, ${plural(s.chunks.length, "chunk", "chunks")}${open ? ", opened" : ""}`,
      toggles: toggleable ? s.key : null,
      expanded: open,
      dotted: unknownDoc,
    }),
  );
  addVersions(out, s, name, asGroup ? groupId : null);
  if (asGroup) {
    const summary = counts(states);
    out.nodes.push(
      makeNode({
        id: groupId,
        kind: "group",
        state: worstState(states),
        column: "chunk",
        label: `${s.chunks.length} chunks`,
        sub: cut(summary),
        title: `${s.chunks.length} chunks of ${name}: ${summary}`,
        aria: `${s.chunks.length} chunks of ${name}, ${summary}`,
        toggles: s.key,
        dotted: unknownDoc,
      }),
    );
    for (const id of new Set(s.chunks.flatMap((c) => c.calls))) {
      out.edge(groupId, `retrieval:${id}`);
    }
    return;
  }
  for (const c of s.chunks) {
    out.nodes.push(chunkNode(c));
    for (const id of c.calls)
      out.edge(`chunk:${c.row.item.ref}`, `retrieval:${id}`);
  }
}

function retrievalNode(c: CallRow): GraphNode {
  const n = c.chunks.length;
  let sub = [
    plural(n, "chunk", "chunks"),
    c.durationMs === null ? null : formatMs(c.durationMs),
  ]
    .filter((x) => x !== null)
    .join(" · ");
  let state: NodeState = "current";
  if (c.status === "failed") {
    sub = "Failed";
    state = "failed";
  } else if (c.status === "unknown") {
    sub = "status not measured";
    state = "not_measured";
  }
  return makeNode({
    id: `retrieval:${c.id}`,
    kind: "retrieval",
    state,
    column: "retrieval",
    label: cut(c.name),
    sub: cut(sub),
    title: c.name,
    aria: `Retrieval ${c.name}, ${sub}`,
  });
}

function answerNode(turn: TurnDetail): GraphNode {
  const tokens = turn.tokensOut;
  let state: NodeState = "current";
  let sub = "answered";
  if (turn.status === "error") {
    state = "failed";
    sub = "Turn failed";
  } else if (tokens === null) {
    state = "not_measured";
    sub = "not measured";
  }
  const spoken = tokens === null ? "tokens not measured" : `${tokens} tokens`;
  return makeNode({
    id: "answer",
    kind: "answer",
    state,
    column: "answer",
    label:
      tokens === null ? "Answer" : `${tokens.toLocaleString("en-GB")} tokens`,
    sub,
    title: "Answer",
    aria: `Answer, ${spoken}, ${sub}`,
  });
}

/**
 * Adds the sources that fit the node budget. Chunks of a document group when `group` is on (or
 * when the flat graph would pass the budget); the documents the budget leaves out are counted.
 */
function addSources(
  out: Collector,
  sources: SourceEntry[],
  fixed: number,
  group: boolean,
  expanded: ReadonlySet<string>,
): { hiddenChunks: number; hiddenDocuments: number } {
  // How many nodes a source takes, as chunks or as one group.
  const size = (s: SourceEntry, grouped: boolean): number =>
    1 + s.versions.length + (grouped ? 1 : s.chunks.length);
  const flat = sources.reduce((n, s) => n + size(s, false), fixed);
  const grouping = group || flat > MAX_NODES;
  // A document groups when grouping is on and it has two or more chunks; the reader can open it.
  const groupable = (s: SourceEntry): boolean =>
    grouping && s.chunks.length > 1;

  // An opened document that no longer fits the budget stays grouped.
  const plan = (
    s: SourceEntry,
    used: number,
  ): "group" | "chunks" | "hidden" => {
    const opened = groupable(s) && expanded.has(s.key);
    const asGroup =
      groupable(s) && !(opened && used + size(s, false) <= MAX_NODES);
    if (used + size(s, asGroup) > MAX_NODES) return "hidden";
    return asGroup ? "group" : "chunks";
  };

  let used = fixed;
  let hiddenChunks = 0;
  let hiddenDocuments = 0;
  for (const s of sources) {
    const how = plan(s, used);
    if (how === "hidden") {
      hiddenChunks += s.chunks.length;
      hiddenDocuments += 1;
      continue;
    }
    used += size(s, how === "group");
    addSource(out, s, how === "group", groupable(s));
  }
  return { hiddenChunks, hiddenDocuments };
}

/** Builds the graph of a turn; null when it has no retrieval to draw. */
export function buildLineageGraph(
  turn: TurnDetail,
  calls: CallRow[],
  options: GraphOptions,
): LineageGraph | null {
  const retrievals = calls.filter((c) => c.retrieval);
  const entries = chunkEntries(retrievals);
  const failedCalls = retrievals.filter((c) => c.status === "failed").length;
  // Nothing to draw: no retrieval, or a retrieval that delivered nothing and did not fail.
  if (retrievals.length === 0 || (entries.length === 0 && failedCalls === 0)) {
    return null;
  }
  const sources = sourcesOf(entries);
  const out = new Collector();

  const { hiddenChunks, hiddenDocuments } = addSources(
    out,
    sources,
    retrievals.length + 1,
    options.compact || entries.length > GROUP_ABOVE,
    options.expanded,
  );
  for (const c of retrievals) {
    out.nodes.push(retrievalNode(c));
    out.edge(`retrieval:${c.id}`, "answer", {
      tone: c.status === "failed" ? "failed" : "neutral",
    });
  }
  out.nodes.push(answerNode(turn));

  // Edges that start at a chunk of a hidden document never got a node.
  const ids = new Set(out.nodes.map((n) => n.id));
  return {
    nodes: out.nodes,
    edges: out.edges.filter((e) => ids.has(e.from) && ids.has(e.to)),
    chunks: entries.length,
    hiddenChunks,
    hiddenDocuments,
    summary: summaryOf(entries, failedCalls),
    attention: entries.some((e) =>
      ["stale", "ambiguous"].includes(e.row.item.lineage.sourceState),
    ),
  };
}

/** Where a node sits: its box and the point where its edges leave and enter. */
export interface Placed {
  node: GraphNode;
  x: number;
  y: number;
  width: number;
  height: number;
  /** Order in the graph, the delay of the entrance. */
  index: number;
  column: number;
}

export interface PlacedEdge {
  edge: GraphEdge;
  /** SVG path in canvas pixels. */
  d: string;
  /** Middle of the path, where the label sits. */
  mx: number;
  my: number;
  /** Column of the source of the edge: edges draw from the left or the top, column by column. */
  column: number;
}

export interface Layout {
  width: number;
  height: number;
  nodes: Placed[];
  edges: PlacedEdge[];
}

export type Orientation = "horizontal" | "vertical";

const NODE_H = 52;
const GAP_SLOT = 12;
const GAP_COL = 56;
const GAP_COL_LABEL = 112;
const GAP_ROW = 40;
const MIN_W = 112;
const MAX_W = 168;
const PHONE_W = 104;

/** Slot (position along the minor axis, in node units) of every node. */
function slotsOf(graph: LineageGraph): Map<string, number> {
  const slot = new Map<string, number>();
  const chunks = graph.nodes.filter((n) => n.column === "chunk");
  chunks.forEach((n, i) => slot.set(n.id, i));
  const mean = (ids: string[]): number | null => {
    const v = ids.flatMap((id) => {
      const s = slot.get(id);
      return s === undefined ? [] : [s];
    });
    return v.length === 0 ? null : v.reduce((a, b) => a + b, 0) / v.length;
  };
  const children = (id: string): string[] =>
    graph.edges.filter((e) => e.from === id).map((e) => e.to);
  for (const col of ["version", "source"] as const) {
    for (const n of graph.nodes.filter((x) => x.column === col)) {
      const m = mean(children(n.id));
      if (m !== null) slot.set(n.id, m);
    }
  }
  const span = Math.max(1, chunks.length) - 1;
  const retrievals = graph.nodes.filter((n) => n.column === "retrieval");
  const step =
    retrievals.length > 1 ? Math.max(1, span / (retrievals.length - 1)) : 0;
  const start = span / 2 - (step * (retrievals.length - 1)) / 2;
  retrievals.forEach((n, i) => slot.set(n.id, start + i * step));
  slot.set("answer", span / 2);
  // Retrievals can start above the first chunk when they are many: shift everything down.
  const min = Math.min(...slot.values());
  if (min < 0) for (const [k, v] of slot) slot.set(k, v - min);
  return slot;
}

/**
 * Pixel layout. `horizontal`: columns left to right, `width` is the room of the canvas.
 * `vertical` (phone): the columns become rows, source on top, answer at the bottom.
 */
export function layoutGraph(
  graph: LineageGraph,
  orientation: Orientation,
  room: number,
): Layout {
  const present = COLUMNS.filter((c) =>
    graph.nodes.some((n) => n.column === c),
  );
  const columnIndex = new Map(present.map((c, i) => [c, i]));
  const slots = slotsOf(graph);
  const extent = Math.max(0, ...slots.values()) + 1;

  const labelled = (c: Column): boolean =>
    graph.edges.some(
      (e) =>
        e.label !== null &&
        graph.nodes.find((n) => n.id === e.from)?.column === c,
    );
  const placed: Placed[] = [];

  if (orientation === "horizontal") {
    const gaps = present
      .slice(0, -1)
      .map((c) => (labelled(c) ? GAP_COL_LABEL : GAP_COL));
    const gapSum = gaps.reduce((a, b) => a + b, 0);
    const w = Math.min(
      MAX_W,
      Math.max(MIN_W, Math.floor((room - gapSum) / present.length)),
    );
    const xOf = (i: number): number =>
      i * w + gaps.slice(0, i).reduce((a, b) => a + b, 0);
    const width = present.length * w + gapSum;
    graph.nodes.forEach((n, index) => {
      const col = columnIndex.get(n.column) ?? 0;
      placed.push({
        node: n,
        x: xOf(col),
        y: (slots.get(n.id) ?? 0) * (NODE_H + GAP_SLOT),
        width: w,
        height: NODE_H,
        index,
        column: col,
      });
    });
    return finish(
      graph,
      placed,
      width,
      extent * (NODE_H + GAP_SLOT) - GAP_SLOT,
      orientation,
    );
  }

  const w = Math.max(
    PHONE_W,
    Math.floor(room / Math.max(1, Math.ceil(extent))) - GAP_SLOT,
  );
  const pitch = w + GAP_SLOT;
  const rowGaps = present
    .slice(0, -1)
    .map((c) => (labelled(c) ? GAP_ROW + 8 : GAP_ROW));
  const yOf = (i: number): number =>
    i * NODE_H + rowGaps.slice(0, i).reduce((a, b) => a + b, 0);
  const height = present.length * NODE_H + rowGaps.reduce((a, b) => a + b, 0);
  const width = Math.max(room, extent * pitch - GAP_SLOT);
  const offset = (width - (extent * pitch - GAP_SLOT)) / 2;
  graph.nodes.forEach((n, index) => {
    const col = columnIndex.get(n.column) ?? 0;
    placed.push({
      node: n,
      x: offset + (slots.get(n.id) ?? 0) * pitch,
      y: yOf(col),
      width: w,
      height: NODE_H,
      index,
      column: col,
    });
  });
  return finish(graph, placed, width, height, orientation);
}

function finish(
  graph: LineageGraph,
  placed: Placed[],
  width: number,
  height: number,
  orientation: Orientation,
): Layout {
  const byId = new Map(placed.map((p) => [p.node.id, p]));
  const edges: PlacedEdge[] = [];
  for (const e of graph.edges) {
    const a = byId.get(e.from);
    const b = byId.get(e.to);
    if (a === undefined || b === undefined) continue;
    let d: string;
    let mx: number;
    let my: number;
    if (orientation === "horizontal") {
      const x1 = a.x + a.width;
      const y1 = a.y + a.height / 2;
      const x2 = b.x;
      const y2 = b.y + b.height / 2;
      const c = (x2 - x1) / 2;
      d = `M${x1} ${y1} C${x1 + c} ${y1} ${x2 - c} ${y2} ${x2} ${y2}`;
      mx = (x1 + x2) / 2;
      my = (y1 + y2) / 2;
    } else {
      const x1 = a.x + a.width / 2;
      const y1 = a.y + a.height;
      const x2 = b.x + b.width / 2;
      const y2 = b.y;
      const c = (y2 - y1) / 2;
      d = `M${x1} ${y1} C${x1} ${y1 + c} ${x2} ${y2 - c} ${x2} ${y2}`;
      mx = (x1 + x2) / 2;
      my = (y1 + y2) / 2;
    }
    edges.push({ edge: e, d, mx, my, column: a.column });
  }
  return { width, height, nodes: placed, edges };
}
