/**
 * Projection of a `ProvenanceGraph` into what the canvas draws: one node model per API node
 * (the label is the visible name of `displayName`, never an id), one edge model per API edge, and
 * a pixel layout: the shared automatic layout (`auto-layout.ts`, left to right, sources first and the
 * turn last) with every edge routed around the cards (`graph-layout.ts`). A cycle (a step that outputs
 * the version it takes, as an embed or upsert does) is cut at its back edge: the layout does not
 * count it, and it is routed as an arc under the pair, from and to the bottom of the two nodes.
 */
import { chunkParts, displayName, turnLabel } from "#shared/display-name";
import { autoLayout, type LayoutNode } from "@/lib/auto-layout";
import type {
  CanvasEdge,
  CanvasLayout,
  CanvasNode,
  Orientation,
  PlacedNode,
} from "@/lib/graph-canvas";
import {
  labelWidth,
  makeBase,
  measureEpoch,
  routedLayout,
} from "@/lib/graph-layout";
import { countOf, plural, versionLabel } from "@/lib/format";
import type { StateTone } from "@/lib/state-tone";
import type {
  AnalyticsGroupNode as GroupNode,
  AnalyticsStepNode as StepNode,
  AnalyticsTurnNode as TurnNode,
  AnalyticsArtifactNodeBody as ArtifactNode,
  AnalyticsProvenanceEdge as ProvenanceEdge,
  AnalyticsProvenanceGraph as ProvenanceGraph,
} from "@/generated/api/types.gen";

type ProvenanceNode = ProvenanceGraph["nodes"][number];
type VersionState = ArtifactNode["versionState"];

/** The longest label of a node; longer ones are cut with an ellipsis. */
const MAX_LABEL = 24;
const NODE_H = 52;
const MIN_W = 96;
const MAX_W = 220;
const LABEL_CHAR = 8.6;
const SUB_CHAR = 7.2;
/** Space between two nodes of a rank, and between ranks: wide enough for the label of the widest edge, within these bounds. */
const NODE_GAP = 14;
const RANK_MIN = 56;
const RANK_MAX = 140;
/** Width of a column with the space after it: the order the edges appear in. */
export const COLUMN_PITCH = 200;
/** Room an arc of a loop edge needs beside the nodes, on each side. */
const LOOP_ROOM = 48;
/** On a phone the nodes are narrower and closer, so the chain keeps a readable zoom in a narrow box. */
const PHONE_MAX_W = 140;
const PHONE_GAP = 8;
const PHONE_LOOP_ROOM = 28;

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

interface ProvModel {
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
      : `unclear · ${plural(n.ambiguous.candidates, "candidate")}`;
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
  if (n.of === "turn") return plural(n.count, "turn");
  if (n.kind === null || n.kind === "") return countOf(n.count, "value");
  return countOf(n.count, n.kind);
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
    plural(steps, "step"),
    unobserved > 0 ? `${plural(unobserved, "link")} not observed` : null,
  ].filter((p) => p !== null);
  return { nodes, edges, summary: parts.join(" · ") };
}

const widthOf = (n: ProvNode, cap: number): number =>
  Math.min(
    cap,
    Math.max(
      MIN_W,
      Math.ceil(
        Math.max(
          n.label.length * LABEL_CHAR + 44 + (n.kind === "artifact" ? 18 : 0),
          (n.sub?.length ?? 0) * SUB_CHAR + 18,
        ),
      ),
    ),
  );

const memo = new WeakMap<
  ProvModel,
  Map<string, CanvasLayout<ProvNode, ProvEdge>>
>();

/**
 * Pixel layout. `horizontal`: ranks left to right, the sources first and the turn last (the canvas
 * shrinks to its minimum fit zoom when wider than its box, then pans). `vertical` (phone): ranks top
 * to bottom. Kept per model and way of reading.
 */
export function layoutProvenance(
  model: ProvModel,
  orientation: Orientation,
): CanvasLayout<ProvNode, ProvEdge> | null {
  if (model.nodes.length === 0) return null;
  // The labels are measured with the font: a layout made before the font loaded is made again.
  const key = `${orientation}|${measureEpoch()}`;
  const known = memo.get(model)?.get(key);
  if (known !== undefined) return known;
  const labels = model.edges.flatMap((e) =>
    e.label === null ? [] : [labelWidth(e.label)],
  );
  const rankGap = Math.min(
    RANK_MAX,
    Math.max(RANK_MIN, Math.max(0, ...labels) + 18),
  );
  const vertical = orientation === "vertical";
  const cap = vertical ? PHONE_MAX_W : MAX_W;
  const laid = autoLayout(
    model.nodes.map((n): LayoutNode => ({
      id: n.id,
      width: widthOf(n, cap),
      height: NODE_H,
    })),
    model.edges.filter((e) => !e.loop).map((e) => ({ from: e.from, to: e.to })),
    {
      orientation,
      nodeGap: vertical ? PHONE_GAP : NODE_GAP,
      rankGap,
      padding: 0,
      header: 0,
      rowGap: 0,
      wrap: Infinity,
      fill: "balanced",
    },
  );
  // A loop is an arc under or over its two nodes: the layout leaves it room on both sides.
  const loopRoom = vertical ? PHONE_LOOP_ROOM : LOOP_ROOM;
  const room = model.edges.some((e) => e.loop) ? loopRoom : 0;
  const alongY = orientation === "horizontal";
  const boxes = laid.boxes.map((b) => ({
    ...b,
    x: b.x + (alongY ? 0 : room),
    y: b.y + (alongY ? room : 0),
  }));
  const base = makeBase({
    width: laid.width + (alongY ? 0 : 2 * room),
    height: laid.height + (alongY ? 2 * room : 0),
    boxes,
  });
  const byId = new Map(model.nodes.map((n) => [n.id, n]));
  const nodes: PlacedNode<ProvNode>[] = [];
  boxes.forEach((box, index) => {
    const node = byId.get(box.id);
    if (node === undefined) return;
    nodes.push({
      node,
      x: box.x,
      y: box.y,
      width: box.width,
      height: box.height,
      index,
      column: Math.max(0, Math.round(box.x / COLUMN_PITCH)),
    });
  });
  const layout = routedLayout(
    base,
    nodes,
    model.edges,
    orientation,
    COLUMN_PITCH,
  );
  const cache =
    memo.get(model) ?? new Map<string, CanvasLayout<ProvNode, ProvEdge>>();
  memo.set(model, cache.set(key, layout));
  return layout;
}
