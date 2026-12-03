/**
 * Projection of a `ProvenanceGraph` (7-3) into what the canvas draws: one node model per API node
 * (the label is the visible name of `displayName`, never an id), one edge model per API edge, and
 * a pixel layout with one column per step of the chain (sources on the left, the turn on the right).
 * A cycle (a step that outputs the version it takes, as an embed or upsert does) is cut at its back
 * edge: that edge is drawn as an arc under the pair (a self-loop) and does not take a column.
 */
import type {
  ArtifactNode,
  GroupNode,
  ProvenanceEdge,
  ProvenanceGraph,
  ProvenanceNode,
  StepNode,
  TurnNode,
  VersionState,
} from "#shared/provenance";
import { chunkParts, displayName, turnLabel } from "#shared/display-name";
import {
  edgePath,
  type CanvasEdge,
  type CanvasLayout,
  type CanvasNode,
  type Orientation,
  type PlacedEdge,
  type PlacedNode,
} from "@/lib/graph-canvas";
import { versionLabel } from "@/lib/format";
import type { StateTone } from "@/lib/state-tone";

/** The longest label of a node; longer ones are cut with an ellipsis. */
const MAX_LABEL = 24;
const NODE_H = 52;
const GAP_SLOT = 12;
const GAP_COL = 56;
const GAP_COL_LABEL = 96;
const GAP_ROW = 44;
const MIN_W = 96;
const MAX_W = 220;
const PHONE_PITCH = 112;
const LABEL_CHAR = 8.6;
const SUB_CHAR = 7.2;
/** Room an arc of a loop edge needs under (or beside) the nodes. */
const LOOP_ROOM = 44;

/** What the node looks like: its icon and border come from this word. */
export type ProvState =
  VersionState | "ambiguous" | "ok" | "failed" | "retried" | "open" | "turn";

export interface ProvNode extends CanvasNode {
  kind: ProvenanceNode["type"];
  state: ProvState;
  label: string;
  /** Second line: the version word of an artifact, the attempt of a step. */
  sub: string | null;
  tone: StateTone;
  /** A record artifact: it carries the database mark. */
  record: boolean;
  /** The artifact the walk started from. */
  start: boolean;
  /** Group nodes: the key `expand` takes. */
  groupKey: string | null;
  source: ProvenanceNode;
}

export interface ProvEdge extends CanvasEdge {
  source: ProvenanceEdge;
  /** The edge returns to an earlier column (a cycle): drawn as an arc. */
  loop: boolean;
}

export interface ProvModel {
  nodes: ProvNode[];
  edges: ProvEdge[];
  /** "3 steps · 1 link not observed" */
  summary: string;
}

const SEVERITY: Record<VersionState, number> = {
  current: 0,
  unknown: 1,
  replaced: 2,
  deleted: 3,
};

const plural = (n: number, one: string, many: string): string =>
  `${n} ${n === 1 ? one : many}`;

function cut(text: string): string {
  return text.length <= MAX_LABEL ? text : `${text.slice(0, MAX_LABEL - 1)}…`;
}

/** The visible name of an artifact node, by its kind; with no title and no source the kind and id it was declared with. */
export function artifactName(a: ArtifactNode): string {
  const { sourceTitle, sourceId, chunkOrdinal, dataSource } = a.facts;
  const known = (v: string | null): boolean => (v?.trim() ?? "") !== "";
  if (a.kind === "document" && (known(sourceTitle) || known(sourceId))) {
    return displayName({ kind: "document", sdkTitle: sourceTitle, sourceId })
      .label;
  }
  if (a.kind === "chunk" && (known(sourceTitle) || known(sourceId))) {
    const parts = chunkParts({
      kind: "chunk",
      sdkTitle: sourceTitle,
      sourceId,
      chunkOrdinal,
    });
    // With no ordinal the chunk is named by its id, so it never reads as its document.
    return parts.chunk === null ? `${parts.document} · ${a.ref}` : parts.label;
  }
  if (a.kind === "record" && (known(sourceTitle) || known(dataSource))) {
    return displayName({
      kind: "record",
      sdkTitle: sourceTitle,
      sourceId,
      dataSource,
    }).label;
  }
  return displayName({
    kind: "artifact",
    artifactKind: a.kind,
    ref: a.ref,
    plain: a.plain,
  }).label;
}

/** The visible label of the version of an artifact node; null when it names none. */
export function artifactVersion(a: ArtifactNode): string | null {
  if (a.versionKey === null || a.versionKey === "") return null;
  const label = versionLabel(
    a.versionLabel,
    a.versionOrdinal === null
      ? null
      : {
          value: a.versionLabel,
          versionOrdinal: a.versionOrdinal,
          firstSeenAt: a.firstSeenAt,
        },
    true,
  );
  // A hash-only version names no version the reader can say.
  return label === "no version" ? null : label;
}

/** Every version state, to walk a `states` count without casting its keys. */
const VERSION_STATES = [
  "current",
  "unknown",
  "replaced",
  "deleted",
] as const satisfies readonly VersionState[];

function worstState(
  states: Partial<Record<VersionState, number>>,
): VersionState {
  let worst: VersionState = "current";
  for (const s of VERSION_STATES) {
    if ((states[s] ?? 0) > 0 && SEVERITY[s] > SEVERITY[worst]) worst = s;
  }
  return worst;
}

const TONE: Record<ProvState, StateTone> = {
  current: "ok",
  replaced: "attention",
  deleted: "attention",
  unknown: "neutral",
  ambiguous: "neutral",
  ok: "ok",
  failed: "failed",
  retried: "neutral",
  open: "neutral",
  turn: "neutral",
};

/** Words of a version state under the label of an artifact. */
function versionWord(a: ArtifactNode): string {
  const v = artifactVersion(a);
  switch (a.versionState) {
    case "current":
      return v ?? "current";
    case "replaced":
      return a.nowVersionLabel === null
        ? "replaced"
        : `replaced · now ${versionLabel(a.nowVersionLabel, null, true)}`;
    case "deleted":
      return "deleted";
    case "unknown":
      return "version unknown";
  }
}

const BASE = { ref: null, tone: "neutral" as StateTone, groupKey: null };

function artifactNode(n: ArtifactNode): ProvNode {
  const name = artifactName(n);
  const state: ProvState = n.ambiguous === null ? n.versionState : "ambiguous";
  const sub =
    n.ambiguous === null
      ? versionWord(n)
      : `unclear · ${plural(n.ambiguous.candidates, "candidate", "candidates")}`;
  const what = n.kind === "" ? "value" : n.kind;
  return {
    ...BASE,
    id: n.id,
    kind: "artifact",
    state,
    tone: TONE[state],
    label: cut(name),
    sub,
    title: `${name} (${what}) — ${sub}`,
    aria: `${name}, ${sub}${n.start ? ", the start of the chain" : ""}`,
    record: n.kind === "record",
    start: n.start,
    source: n,
  };
}

/** The state word of a step: open before ended, a failed attempt a later one took over is retried. */
function stepState(n: StepNode): ProvState {
  if (n.endedAt === null) return "open";
  if (n.status === "ok") return "ok";
  return n.superseded ? "retried" : "failed";
}

function stepNode(n: StepNode): ProvNode {
  const name = displayName({ kind: "step", name: n.name }).label;
  const state = stepState(n);
  const attempt = n.attempt === null ? null : `try ${n.attempt}`;
  const word = state === "failed" || state === "open" ? state : null;
  const parts = state === "retried" ? ["retried"] : [word, attempt];
  const sub = parts.filter((p) => p !== null).join(" · ");
  const said = sub === "" ? name : `${name}, ${sub}`;
  return {
    ...BASE,
    id: n.id,
    kind: "step",
    state,
    tone: TONE[state],
    label: cut(name),
    sub: sub === "" ? null : sub,
    title: `Step ${said}`,
    aria: `Step ${said}`,
    record: false,
    start: false,
    source: n,
  };
}

/** "no conversation" only for a turn with none; else the conversation's name (its declared title, else dated). */
function conversationSub(n: TurnNode): string {
  if (n.conversationRef === null) return "no conversation";
  if (n.conversationStartedAt === null)
    return n.conversationTitle ?? "Conversation";
  return displayName({
    kind: "conversation",
    sdkTitle: n.conversationTitle,
    topics: { documents: [], documentCount: 0, tools: [], toolCount: 0 },
    startedAt: n.conversationStartedAt,
  }).label;
}

function turnNode(n: TurnNode): ProvNode {
  const label = turnLabel(n.seq);
  const sub = conversationSub(n);
  return {
    ...BASE,
    id: n.id,
    kind: "turn",
    state: "turn",
    label,
    sub: cut(sub),
    title: `${label} — ${sub}`,
    aria: `${label}, ${sub}. Opens the turn`,
    record: false,
    start: false,
    source: n,
  };
}

/** `50 chunks`, `3 turns`, `4 values`. */
function groupWhat(n: GroupNode): string {
  if (n.of === "turn") return plural(n.count, "turn", "turns");
  if (n.kind === null || n.kind === "") return `${n.count} values`;
  return `${n.count} ${n.kind}${n.kind.endsWith("s") ? "" : "s"}`;
}

function groupNode(n: GroupNode): ProvNode {
  const what = groupWhat(n);
  const state: ProvState = n.of === "turn" ? "turn" : worstState(n.states);
  const counts = VERSION_STATES.map((s) => [s, n.states[s] ?? 0] as const)
    .filter(([, c]) => c > 0)
    .map(([s, c]) => `${c} ${s}`)
    .join(", ");
  const said = counts === "" ? what : `${what}, ${counts}`;
  return {
    ...BASE,
    id: n.id,
    kind: "group",
    state,
    tone: TONE[state],
    label: cut(what),
    sub: counts === "" ? null : cut(counts),
    title: `${said}. Press to show them`,
    aria: `${said}. Press to show them`,
    record: false,
    start: false,
    groupKey: n.groupKey,
    source: n,
  };
}

function modelNode(n: ProvenanceNode): ProvNode {
  switch (n.type) {
    case "artifact":
      return artifactNode(n);
    case "step":
      return stepNode(n);
    case "turn":
      return turnNode(n);
    case "group":
      return groupNode(n);
  }
}

/** Text on an edge; null for the plain, declared ones. */
function edgeLabel(e: ProvenanceEdge): string | null {
  if (e.kind === "consumption") return null;
  if (e.ended === "failed") return "failed";
  if (e.ended === "discarded") return "discarded";
  if (e.ended === "no_output") return "no output";
  if (e.confidence === "matched") return "matched";
  if (e.confidence === "unobserved") return "not observed";
  return null;
}

/**
 * The edges that close a cycle. A step that outputs what it takes (A -> S and S -> A) loops at S -> A,
 * whatever the walk order; any other cycle is cut at the back edge of a depth-first walk from the sources.
 */
function backEdges(nodes: ProvNode[], edges: ProvEdge[]): Set<string> {
  const pairs = new Set(edges.map((e) => `${e.from}>${e.to}`));
  const back = new Set<string>(
    edges
      .filter(
        (e) => e.from.startsWith("step:") && pairs.has(`${e.to}>${e.from}`),
      )
      .map((e) => e.id),
  );
  const out = new Map<string, ProvEdge[]>();
  const indegree = new Map<string, number>(nodes.map((n) => [n.id, 0]));
  for (const e of edges.filter((x) => !back.has(x.id))) {
    out.set(e.from, [...(out.get(e.from) ?? []), e]);
    indegree.set(e.to, (indegree.get(e.to) ?? 0) + 1);
  }
  const state = new Map<string, "open" | "done">();
  const visit = (root: string): void => {
    const stack: { id: string; next: number }[] = [{ id: root, next: 0 }];
    state.set(root, "open");
    while (stack.length > 0) {
      const top = stack[stack.length - 1];
      if (top === undefined) break;
      const e = out.get(top.id)?.[top.next++];
      if (e === undefined) {
        state.set(top.id, "done");
        stack.pop();
      } else if (state.get(e.to) === "open") {
        back.add(e.id);
      } else if (state.get(e.to) === undefined) {
        state.set(e.to, "open");
        stack.push({ id: e.to, next: 0 });
      }
    }
  };
  const roots = [...nodes.filter((n) => indegree.get(n.id) === 0), ...nodes];
  for (const n of roots) if (!state.has(n.id)) visit(n.id);
  return back;
}

/** Column of every node: the longest path from a source over the edges that are no loop. */
function columnsOf(nodes: ProvNode[], edges: ProvEdge[]): Map<string, number> {
  const column = new Map<string, number>(nodes.map((n) => [n.id, 0]));
  const forward = edges.filter((e) => !e.loop);
  // Longest path on a DAG: relax once per node is enough.
  for (let pass = 0; pass < nodes.length; pass++) {
    let changed = false;
    for (const e of forward) {
      const next = (column.get(e.from) ?? 0) + 1;
      if (next > (column.get(e.to) ?? 0)) {
        column.set(e.to, next);
        changed = true;
      }
    }
    if (!changed) break;
  }
  return column;
}

/** Projects the API graph: nodes, edges (loops marked) and the summary line. */
export function projectProvenance(graph: ProvenanceGraph): ProvModel {
  const nodes = graph.nodes.map(modelNode);
  const known = new Set(nodes.map((n) => n.id));
  const edges: ProvEdge[] = graph.edges
    .filter((e) => known.has(e.from) && known.has(e.to))
    .map((e) => ({
      id: e.id,
      from: e.from,
      to: e.to,
      label: edgeLabel(e),
      dotted: e.confidence === "unobserved",
      source: e,
      loop: false,
    }));
  const back = backEdges(nodes, edges);
  for (const e of edges) e.loop = back.has(e.id);
  const steps = nodes.filter((n) => n.kind === "step").length;
  const unobserved = edges.filter(
    (e) => e.source.confidence === "unobserved",
  ).length;
  const parts = [
    plural(steps, "step", "steps"),
    unobserved > 0
      ? `${plural(unobserved, "link", "links")} not observed`
      : null,
  ].filter((p) => p !== null);
  return { nodes, edges, summary: parts.join(" · ") };
}

const widthOf = (n: ProvNode): number =>
  Math.min(
    MAX_W,
    Math.max(
      MIN_W,
      Math.ceil(
        Math.max(
          n.label.length * LABEL_CHAR + 44 + (n.record ? 18 : 0),
          (n.sub?.length ?? 0) * SUB_CHAR + 18,
        ),
      ),
    ),
  );

type Slots = Map<string, number>;
type Columns = Map<string, number>;

/**
 * Slots (position along the minor axis, in node units) of every node: the mean of what comes
 * before it, pushed down so nodes of a column never overlap. Returns them and how many there are.
 */
function slotsOf(
  model: ProvModel,
  column: Columns,
  columnCount: number,
): { slot: Slots; count: number } {
  const slot: Slots = new Map();
  let count = 0;
  for (let c = 0; c < columnCount; c++) {
    const want = (n: ProvNode): number => {
      const before = model.edges
        .filter((e) => !e.loop && e.to === n.id)
        .map((e) => slot.get(e.from))
        .filter((s) => s !== undefined);
      return before.length === 0
        ? Number.POSITIVE_INFINITY
        : before.reduce((a, b) => a + b, 0) / before.length;
    };
    const ordered = model.nodes
      .filter((n) => column.get(n.id) === c)
      .map((n, i) => ({ n, i, w: want(n) }))
      .sort((a, b) => (a.w === b.w ? a.i - b.i : a.w - b.w));
    let next = 0;
    for (const { n, w } of ordered) {
      const at = Number.isFinite(w) ? Math.max(next, w) : next;
      slot.set(n.id, at);
      next = at + 1;
    }
    count = Math.max(count, next);
  }
  return { slot, count: Math.max(1, Math.ceil(count)) };
}

interface Placement {
  width: number;
  height: number;
  nodes: PlacedNode<ProvNode>[];
}

/** Whether an edge that leaves column `c` carries a label (the gap after it is wider). */
const labelled = (model: ProvModel, column: Columns, c: number): boolean =>
  model.edges.some(
    (e) => e.label !== null && !e.loop && column.get(e.from) === c,
  );

/** Every node of the model with the box `box` gives it, in its column. */
function placeNodes(
  model: ProvModel,
  column: Columns,
  box: (
    n: ProvNode,
    c: number,
  ) => Pick<PlacedNode<ProvNode>, "x" | "y" | "width" | "height">,
): PlacedNode<ProvNode>[] {
  return model.nodes.map((n, index) => {
    const c = column.get(n.id) ?? 0;
    return { node: n, index, column: c, ...box(n, c) };
  });
}

/** Columns left to right, each as wide as its widest node. */
function placeHorizontal(
  model: ProvModel,
  column: Columns,
  columnCount: number,
  slots: { slot: Slots; count: number },
): Placement {
  const widths = Array.from({ length: columnCount }, (_, c) =>
    Math.max(
      MIN_W,
      ...model.nodes.filter((n) => column.get(n.id) === c).map(widthOf),
    ),
  );
  const xs: number[] = [];
  let x = 0;
  widths.forEach((w, c) => {
    xs.push(x);
    x += w + (labelled(model, column, c) ? GAP_COL_LABEL : GAP_COL);
  });
  const nodes = placeNodes(model, column, (n, c) => ({
    x: xs[c] ?? 0,
    y: (slots.slot.get(n.id) ?? 0) * (NODE_H + GAP_SLOT),
    width: widths[c] ?? MIN_W,
    height: NODE_H,
  }));
  const loop = model.edges.some((e) => e.loop) ? LOOP_ROOM : 0;
  return {
    width: (xs.at(-1) ?? 0) + (widths.at(-1) ?? MIN_W),
    height: slots.count * (NODE_H + GAP_SLOT) - GAP_SLOT + loop,
    nodes,
  };
}

/** Phone: the columns become rows, the sources on top. */
function placeVertical(
  model: ProvModel,
  column: Columns,
  columnCount: number,
  slots: { slot: Slots; count: number },
  room: number,
): Placement {
  const pitch = Math.max(PHONE_PITCH, Math.floor(room / slots.count));
  const ys: number[] = [];
  let y = 0;
  for (let c = 0; c < columnCount; c++) {
    ys.push(y);
    y += NODE_H + (labelled(model, column, c) ? GAP_ROW + 8 : GAP_ROW);
  }
  const inner = Math.max(room, slots.count * pitch);
  const offset = (inner - slots.count * pitch) / 2;
  const nodes = placeNodes(model, column, (n, c) => ({
    x: offset + (slots.slot.get(n.id) ?? 0) * pitch,
    y: ys[c] ?? 0,
    width: pitch - GAP_SLOT,
    height: NODE_H,
  }));
  const loop = model.edges.some((e) => e.loop) ? LOOP_ROOM : 0;
  return { width: inner + loop, height: (ys.at(-1) ?? 0) + NODE_H, nodes };
}

/** A loop: out of the bottom (the right side on a phone) of `a` and back into `b`. */
function loopPath(
  a: PlacedNode<ProvNode>,
  b: PlacedNode<ProvNode>,
  orientation: Orientation,
): { d: string; mx: number; my: number } {
  const h = orientation === "horizontal";
  const x1 = h ? a.x + a.width / 2 : a.x + a.width;
  const y1 = h ? a.y + a.height : a.y + a.height / 2;
  const x2 = h ? b.x + b.width / 2 : b.x + b.width;
  const y2 = h ? b.y + b.height : b.y + b.height / 2;
  const d = h
    ? `M${x1} ${y1} C${x1} ${y1 + LOOP_ROOM} ${x2} ${y2 + LOOP_ROOM} ${x2} ${y2}`
    : `M${x1} ${y1} C${x1 + LOOP_ROOM} ${y1} ${x2 + LOOP_ROOM} ${y2} ${x2} ${y2}`;
  return {
    d,
    mx: h ? (x1 + x2) / 2 : Math.max(x1, x2) + LOOP_ROOM * 0.75,
    my: h ? Math.max(y1, y2) + LOOP_ROOM * 0.75 : (y1 + y2) / 2,
  };
}

/**
 * Pixel layout. `horizontal`: columns left to right (the canvas scrolls when wider than `room`).
 * `vertical` (phone): columns become rows, the sources on top.
 */
export function layoutProvenance(
  model: ProvModel,
  orientation: Orientation,
  room: number,
): CanvasLayout<ProvNode, ProvEdge> {
  const column = columnsOf(model.nodes, model.edges);
  const columnCount = Math.max(0, ...column.values()) + 1;
  const slots = slotsOf(model, column, columnCount);
  const placed =
    orientation === "horizontal"
      ? placeHorizontal(model, column, columnCount, slots)
      : placeVertical(model, column, columnCount, slots, room);
  const byId = new Map(placed.nodes.map((p) => [p.node.id, p]));
  const edges: PlacedEdge<ProvEdge>[] = [];
  for (const e of model.edges) {
    const a = byId.get(e.from);
    const b = byId.get(e.to);
    if (a === undefined || b === undefined) continue;
    const path = e.loop
      ? loopPath(a, b, orientation)
      : edgePath(a, b, orientation);
    edges.push({ edge: e, ...path, column: a.column });
  }
  return { ...placed, edges };
}
