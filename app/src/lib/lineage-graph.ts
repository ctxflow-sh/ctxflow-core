/**
 * Lineage graph of a turn: Source → Version served → Chunk → Retrieval → Answer. A record
 * a tool read takes the place of a chunk: its source is the declared data source and its node
 * is a `record` node named `<source> · <id>`, with no index to show. A pure
 * projection of the calls of the turn (`callRows`), so every label and state is the one of the
 * chunk rows: the graph never composes a name or a state itself. `layoutGraph` turns the model
 * into pixels for either orientation. Nodes and edges are identified by id (`source_id`,
 * `item_ref`); the name is only the visible label.
 */
import { DECLARED_SOURCE_ID } from "#shared/agent-read";
import type {
  AnalyticsTurnDetailBody as TurnDetail,
  AnalyticsItemLineageBody,
} from "@/generated/api/types.gen";
import type { CanvasLayout, Orientation, PlacedNode } from "@/lib/graph-canvas";
import { makeBase, measureEpoch, routedLayout } from "@/lib/graph-layout";
import { formatMs, plural, statusHint, statusLabel } from "@/lib/format";
import { itemRows, nowVersion, sourceMoved } from "@/lib/turn-view";
import type { CallRow, ChunkRow } from "@/lib/turn-view";

type NodeKind =
  "source" | "version" | "chunk" | "record" | "retrieval" | "answer" | "group";
/** The state of the source of a retrieved item. */
type SourceState = AnalyticsItemLineageBody["sourceState"];

export type NodeState = SourceState | "not_measured" | "failed";

/** Columns from the source to the answer. */
const COLUMNS = ["source", "version", "chunk", "retrieval", "answer"] as const;
type Column = (typeof COLUMNS)[number];

/** A chunk-level view paints at most this many nodes. */
const MAX_NODES = 40;
/** Above this many chunks the chunks of each document are grouped. */
const GROUP_ABOVE = 24;
/** The longest label of a node; longer ones are cut with an ellipsis. */
const MAX_LABEL = 24;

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
  /** The `item_ref` of every chunk the node stands for: its own for a chunk, those of its document for a group. */
  members: string[];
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

interface LineageGraph {
  nodes: GraphNode[];
  edges: GraphEdge[];
  /** Chunks and records of the turn, and those left out by the node budget. */
  chunks: number;
  hiddenChunks: number;
  hiddenDocuments: number;
  /** Of the hidden ones, how many are records (the text names them apart). */
  hiddenRecords: number;
  /** "3 chunks, 1 stale, 1 unknown": the text of the group and of the toggle. */
  summary: string;
}

interface GraphOptions {
  /** Phone: the chunks of a document with two or more are grouped. */
  compact: boolean;
  /** Documents (source keys) the reader opened. */
  expanded: ReadonlySet<string>;
}

const SEVERITY: Record<SourceState, number> = {
  current: 0,
  unknown: 1,
  ambiguous: 2,
  stale: 3,
};

/** The worst state of a set: stale > ambiguous > unknown > current. */
function worstState(states: readonly SourceState[]): SourceState {
  return states.reduce<SourceState>(
    (w, s) => (SEVERITY[s] > SEVERITY[w] ? s : w),
    "current",
  );
}

/** Cut at `MAX_LABEL` characters with an ellipsis. */
function cut(text: string): string {
  return text.length <= MAX_LABEL ? text : `${text.slice(0, MAX_LABEL - 1)}…`;
}

/** One word for a chunk state, as the node says it. */
function stateWord(state: SourceState, deleted: boolean): string {
  if (state === "stale") return deleted ? "deleted" : "stale";
  if (state === "ambiguous") return "unclear";
  return state;
}

interface ChunkEntry {
  row: ChunkRow;
  /** Ids of the retrieval calls that delivered it. */
  calls: string[];
  /** The rank it had in each of them. */
  ranks: number[];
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

/** The source key: the `source_id` of a document, or the data source of the records (`record:`). */
function sourceKeyOf(r: ChunkRow): string {
  if (r.kind === "record") {
    return `record:${r.dataSource ?? ""}`;
  }
  return r.item.declaredSource?.[DECLARED_SOURCE_ID] || "";
}

/** The source holds records (the `record:` prefix of the key keeps it apart from documents, also without a data source). */
const isRecords = (s: SourceEntry): boolean =>
  s.chunks[0]?.row.kind === "record";

/** The name of a source node: the document, or the data source of its records. */
function sourceName(s: SourceEntry): string {
  const first = s.chunks[0]?.row;
  if (first?.kind === "record") return first.dataSource ?? "Unknown record";
  return first?.document ?? "Unknown document";
}

/** "3 chunks", "2 records": the noun follows the kind of the entries (records are no chunks). */
function itemsOf(
  rows: readonly Pick<ChunkRow, "kind">[],
  distinct = false,
): string {
  const records = rows.filter((r) => r.kind === "record").length;
  const chunks = rows.length - records;
  const d = distinct ? "distinct " : "";
  return [
    chunks > 0 || records === 0 ? plural(chunks, "chunk", `${d}chunks`) : null,
    records > 0 ? plural(records, "record", `${d}records`) : null,
  ]
    .filter((x) => x !== null)
    .join(", ");
}

/** One entry per `item_ref`, in the order of first appearance. */
function chunkEntries(retrievals: CallRow[]): ChunkEntry[] {
  const byRef = new Map<string, ChunkEntry>();
  for (const call of retrievals) {
    for (const row of call.chunks) {
      const seen = byRef.get(row.item.ref);
      if (seen) {
        seen.calls.push(call.id);
        seen.ranks.push(row.item.rank);
        continue;
      }
      const l = row.item.lineage;
      byRef.set(row.item.ref, {
        row,
        calls: [call.id],
        ranks: [row.item.rank],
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

function counts(states: readonly SourceState[]): string {
  const n = new Map<SourceState, number>();
  for (const s of states) n.set(s, (n.get(s) ?? 0) + 1);
  return (["stale", "ambiguous", "unknown", "current"] as const)
    .filter((s) => n.has(s))
    .map((s) => `${n.get(s)} ${s === "ambiguous" ? "unclear" : s}`)
    .join(", ");
}

/** "3 chunks, 1 stale, 1 unknown" (the states other than current), plus failed calls. */
function summaryOf(
  entries: ChunkEntry[],
  rows: number,
  failedCalls: number,
): string {
  // A chunk delivered by two retrievals is one node: say so when the list has more rows.
  const parts = [
    itemsOf(
      entries.map((e) => e.row),
      rows > entries.length,
    ),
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
    members: [],
    toggles: null,
    expanded: false,
    dotted: false,
    changedAfter: false,
    deleted: false,
    ...n,
  };
}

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
  const record = r.kind === "record";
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
    kind: record ? "record" : "chunk",
    state,
    column: "chunk",
    label: cut(r.ordinal ?? r.document),
    sub: `#${r.item.rank} · ${stateWord(state, e.deleted)}`,
    title: `${name} · ${r.item.ref}`,
    aria: `${record ? "Record " : ""}${name}, ${e.ranks.length > 1 ? "ranks" : "rank"} ${e.ranks.join(", ")}, ${detail.join(", ")}`,
    ref: r.item.ref,
    members: [r.item.ref],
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

/** A version is stale (amber) when its source moved; else the worst state of its chunks. */
function versionState(
  v: VersionEntry,
  unknownDoc: boolean,
  states: SourceState[],
): NodeState {
  if (unknownDoc) return "unknown";
  return v.chunks.some((c) => c.moved) ? "stale" : worstState(states);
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
  // A record has no index: no index names on its version.
  const indexes = isRecords(s)
    ? ""
    : [...new Set(v.chunks.flatMap((c) => c.row.item.lineage.indexNames))].join(
        ", ",
      );
  const aria = [
    `Version ${label} of ${name}`,
    moved,
    indexes === "" ? null : `index ${indexes}`,
  ].filter((x) => x !== null);
  const states = v.chunks.map((c) => c.row.item.lineage.sourceState);
  return makeNode({
    id: `version:${s.key}:${v.key}`,
    kind: "version",
    // Amber when the source moved since the retrieval, whatever the verdict of its chunks.
    state: versionState(v, unknownDoc, states),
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

/** How a document is drawn: all its chunks, one group node, or (dense) no version nodes at all. */
type Mode = "chunks" | "group" | "dense";

/** The links from a node that stands for chunks to the retrievals that delivered them. */
function linkToRetrievals(
  out: Collector,
  from: string,
  chunks: ChunkEntry[],
): void {
  for (const id of new Set(chunks.flatMap((c) => c.calls))) {
    out.edge(from, `retrieval:${id}`);
  }
}

/** The node that stands for all the chunks of a document. */
function groupNode(s: SourceEntry, name: string): GraphNode {
  const summary = counts(s.chunks.map((c) => c.row.item.lineage.sourceState));
  const versions = plural(s.versions.length, "version");
  const items = itemsOf(s.chunks.map((c) => c.row));
  return makeNode({
    id: `group:${s.key}`,
    kind: "group",
    state: worstState(s.chunks.map((c) => c.row.item.lineage.sourceState)),
    column: "chunk",
    label: items,
    sub: cut(summary),
    title: `${items} of ${name}, ${versions}: ${summary}`,
    aria: `${items} of ${name}, ${versions}, ${summary}`,
    members: s.chunks.map((c) => c.row.item.ref),
    toggles: s.key,
    dotted: s.key === "",
  });
}

/** The node of a source: a document, or the data source of records. */
function sourceNode(
  s: SourceEntry,
  name: string,
  toggleable: boolean,
  open: boolean,
): GraphNode {
  const unknownDoc = s.key === "";
  const items = itemsOf(s.chunks.map((c) => c.row));
  return makeNode({
    id: `source:${s.key}`,
    kind: "source",
    state: unknownDoc
      ? "unknown"
      : worstState(s.chunks.map((c) => c.row.item.lineage.sourceState)),
    column: "source",
    label: cut(name),
    // The key of a record source is internal: its title is the name alone.
    title: unknownDoc || isRecords(s) ? name : `${name} · ${s.key}`,
    aria: `${isRecords(s) ? "Source" : "Document"} ${name}, ${items}${open ? ", opened" : ""}`,
    toggles: toggleable ? s.key : null,
    expanded: open,
    dotted: unknownDoc,
  });
}

/** One document: its source node and, by `mode`, versions with chunks or a group node. */
function addSource(
  out: Collector,
  s: SourceEntry,
  mode: Mode,
  toggleable: boolean,
): void {
  const unknownDoc = s.key === "";
  const name = sourceName(s);
  const open = toggleable && mode === "chunks";
  out.nodes.push(sourceNode(s, name, toggleable, open));
  const asGroup = mode !== "chunks";
  if (mode === "dense") {
    // Versions collapse into the document: source → group (or its only chunk).
    const only = s.chunks.length === 1 ? s.chunks[0] : undefined;
    const target = only ? chunkNode(only) : groupNode(s, name);
    out.nodes.push(target);
    const moved = movedLabel({ key: "", chunks: s.chunks });
    out.edge(`source:${s.key}`, target.id, {
      label: moved,
      dotted: unknownDoc,
      tone: moved === null ? "neutral" : "attention",
    });
    linkToRetrievals(out, target.id, s.chunks);
    return;
  }
  addVersions(out, s, name, asGroup ? `group:${s.key}` : null);
  if (asGroup) {
    out.nodes.push(groupNode(s, name));
    linkToRetrievals(out, `group:${s.key}`, s.chunks);
    return;
  }
  for (const c of s.chunks) {
    out.nodes.push(chunkNode(c));
    linkToRetrievals(out, `chunk:${c.row.item.ref}`, [c]);
  }
}

function retrievalNode(c: CallRow): GraphNode {
  let sub = [
    itemsOf(c.chunks),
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

/** Tokens and the status of the turn, both only as measured; never red (red is a failed call). */
function answerNode(turn: TurnDetail): GraphNode {
  const tokens = turn.tokensOut;
  let state: NodeState = "current";
  // Only a failed turn is marked, in words and in the neutral tone (red is a failed call).
  let sub: string | null = statusLabel(turn.status);
  if (tokens === null) {
    state = "not_measured";
    sub = "not measured";
  } else if (turn.status === "error") {
    state = "unknown";
  }
  const spoken = tokens === null ? "tokens not measured" : `${tokens} tokens`;
  const hint = statusHint(turn.status);
  return makeNode({
    id: "answer",
    kind: "answer",
    state,
    column: "answer",
    label:
      tokens === null ? "Answer" : `${tokens.toLocaleString("en-GB")} tokens`,
    sub,
    // The hint of the status is the one the list shows; nothing new is said.
    title: hint === undefined ? "Answer" : `Answer · ${hint}`,
    aria: [`Answer, ${spoken}`, sub, hint].filter((x) => x != null).join(", "),
  });
}

/** Nodes a document takes in each mode. */
function sizeOf(s: SourceEntry, mode: Mode): number {
  if (mode === "dense") return 2;
  return 1 + s.versions.length + (mode === "group" ? 1 : s.chunks.length);
}

/**
 * Adds the sources that fit the node budget, with up to three levels of grouping: all chunks,
 * one group per document, and (dense) no version nodes. Documents the budget still leaves out
 * are counted for "+N more".
 */
function addSources(
  out: Collector,
  sources: SourceEntry[],
  fixed: number,
  group: boolean,
  expanded: ReadonlySet<string>,
): { hiddenChunks: number; hiddenDocuments: number; hiddenRecords: number } {
  const total = (mode: (s: SourceEntry) => Mode): number =>
    sources.reduce((n, s) => n + sizeOf(s, mode(s)), fixed);
  const grouping = group || total(() => "chunks") > MAX_NODES;
  // A document groups when grouping is on and it has two or more chunks; the reader can open it.
  const groupable = (s: SourceEntry): boolean =>
    grouping && s.chunks.length > 1;
  const level1 = (s: SourceEntry): Mode => (groupable(s) ? "group" : "chunks");
  const dense = grouping && total(level1) > MAX_NODES;

  // The richest mode that still fits; an opened document is the richest.
  const modes = (s: SourceEntry): Mode[] => {
    const rest: Mode[] = dense ? ["dense"] : [level1(s), "dense"];
    return groupable(s) && expanded.has(s.key) ? ["chunks", ...rest] : rest;
  };
  let used = fixed;
  let hiddenChunks = 0;
  let hiddenDocuments = 0;
  let hiddenRecords = 0;
  for (const s of sources) {
    const mode = modes(s).find((m) => used + sizeOf(s, m) <= MAX_NODES);
    if (mode === undefined) {
      hiddenChunks += s.chunks.length;
      hiddenDocuments += 1;
      if (isRecords(s)) hiddenRecords += s.chunks.length;
      continue;
    }
    used += sizeOf(s, mode);
    addSource(out, s, mode, groupable(s));
  }
  return { hiddenChunks, hiddenDocuments, hiddenRecords };
}

/** Builds the graph of a turn; null when it has no retrieval to draw. */
export function buildLineageGraph(
  turn: TurnDetail,
  calls: CallRow[],
  options: GraphOptions,
): LineageGraph | null {
  const retrievals = itemRows(turn, calls).filter((c) => c.retrieval);
  const entries = chunkEntries(retrievals);
  const failedCalls = retrievals.filter((c) => c.status === "failed").length;
  // Nothing to draw: no retrieval, or a retrieval that delivered nothing and did not fail.
  if (retrievals.length === 0 || (entries.length === 0 && failedCalls === 0)) {
    return null;
  }
  const out = new Collector();
  const { hiddenChunks, hiddenDocuments, hiddenRecords } = addSources(
    out,
    sourcesOf(entries),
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
    hiddenRecords,
    summary: summaryOf(
      entries,
      retrievals.reduce((n, c) => n + c.chunks.length, 0),
      failedCalls,
    ),
  };
}

/** The node that stands for an item: its own chunk node, else the group that holds it. */
export function nodeOf(
  graph: Pick<LineageGraph, "nodes">,
  itemRef: string,
): GraphNode | undefined {
  const own = graph.nodes.filter((n) => n.members.includes(itemRef));
  return own.find((n) => n.ref === itemRef) ?? own[0];
}

/**
 * The path of one item through the graph: the node that stands for it (its chunk, or the group that
 * holds it), everything upstream (version, source) and downstream (retrievals, answer), and the
 * edges between them. A grouped item lights its whole group and every retrieval of the group, not only
 * its own. Null when the item has no node (its document was left out of the budget).
 */
export function lineagePath(
  graph: Pick<LineageGraph, "nodes" | "edges">,
  itemRef: string,
): { nodes: Set<string>; edges: Set<string> } | null {
  const start = nodeOf(graph, itemRef);
  if (start === undefined) return null;
  const nodes = new Set<string>([start.id]);
  const edges = new Set<string>();
  const walk = (next: (e: GraphEdge) => [string, string]): void => {
    const queue = [start.id];
    for (let id = queue.shift(); id !== undefined; id = queue.shift()) {
      for (const e of graph.edges) {
        const [here, there] = next(e);
        if (here !== id) continue;
        edges.add(e.id);
        if (!nodes.has(there)) {
          nodes.add(there);
          queue.push(there);
        }
      }
    }
  };
  walk((e) => [e.from, e.to]);
  walk((e) => [e.to, e.from]);
  return { nodes, edges };
}

/** Width of a column with the gap after it, about: the order the edges appear in. */
export const COLUMN_PITCH = 220;
const NODE_H = 52;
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
const MIN_W = 96;
const MAX_W = 250;
const PHONE_PITCH = 100;
/** Approximate width of a character at the label and the sub-label size. */
const LABEL_CHAR = 8.6;
const SUB_CHAR = 7.2;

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
  const w = nodes.map((n) =>
    Math.max(
      n.label.length * LABEL_CHAR +
        44 +
        (n.changedAfter ? 10 : 0) +
        (n.kind === "record" ? 18 : 0),
      (n.sub?.length ?? 0) * SUB_CHAR + 18,
    ),
  );
  return Math.min(MAX_W, Math.max(MIN_W, Math.ceil(Math.max(0, ...w))));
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
  const base = makeBase({
    width,
    height,
    boxes: placed.map((p) => ({
      id: p.node.id,
      x: p.x,
      y: p.y,
      width: p.width,
      height: p.height,
      row: 0,
    })),
  });
  return routedLayout(base, placed, graph.edges, orientation, COLUMN_PITCH);
}
