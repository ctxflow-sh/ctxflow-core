/**
 * Layout of the lanes of the ledger timeline: where each event goes (a mark, or a block at deep
 * zoom), the marks that stand for several events of one millisecond, the thread that joins each
 * event to the next by `seq`, the slots of the milliseconds and the stubs at the edges. Pure: the
 * component draws what this returns.
 */
import { formatClockMs } from "#shared/format-time";
import { SPREAD_PX_PER_MS, type TimeWindow } from "@/lib/ledger-timeline";
import type { LedgerKind } from "@/lib/ledger";
import type {
  LedgerEventSummaryBody,
  LedgerFloorBody,
} from "@/generated/api/types.gen";

/** The lanes from top to bottom. */
export const LANE_KINDS: readonly LedgerKind[] = ["span", "resource", "scope"];
/** Height of the ruler row. */
export const RULER_PX = 26;
/** Height of a lane: with marks, and with blocks. */
const LANE_PX = 40;
const BLOCK_LANE_PX = 56;
/** Size of a block, and the room between two events from which the lanes draw blocks. */
export const BLOCK_W = 104;
export const BLOCK_H = 42;
export const BLOCK_GAP_PX = 190;
/** Width of the stub the floor box hangs from. */
export const FLOOR_STUB_PX = 56;

/** A mark of the lanes: one event, or the events of one kind received in the same millisecond. */
export interface LaneMark {
  key: string;
  kind: LedgerKind;
  x: number;
  y: number;
  /** The event it opens: the newest of its group. */
  seq: number;
  count: number;
  redacted: boolean;
  hash: string;
  label: string;
}

/** The link of the thread between an event and the next one by `seq`. */
interface ThreadLink {
  key: string;
  older: number;
  newer: number;
  d: string;
  state: "normal" | "hot" | "broken";
  /** Events that a hidden trace keeps out between the two. */
  hidden: number;
  title: string;
  /** Where the hash of the older event goes between two blocks. */
  mid: { x: number; y: number };
  olderHash: string;
}

/** Where the thread leaves the view because the chain goes on. */
interface EdgeStub {
  side: "left" | "right";
  x: number;
  y: number;
  /** The stub runs from the edge of the view to the event at `x`. */
  edge: number;
}

export interface LaneLayout {
  blocks: boolean;
  laneHeight: number;
  marks: LaneMark[];
  links: ThreadLink[];
  /** Milliseconds drawn as slots (spread mode). */
  slots: { x: number; width: number }[];
  /** Events in view by kind. */
  counts: Record<LedgerKind, number>;
  stubs: EdgeStub[];
  floorStub: { x: number; y: number; floor: LedgerFloorBody } | null;
  /** x of each event by `seq`, for the playhead. */
  xOf: Map<number, number>;
}

/** What the timeline card and its lanes both show: the window, the events in it and the open event. */
export interface LaneView {
  window: TimeWindow;
  /** The kept chain: the window never leaves it. */
  range: TimeWindow;
  events: LedgerEventSummaryBody[];
  /** Events recorded in the window (hidden traces included); more than the dense limit draws the density. */
  recorded: number | null;
  openSeq: number | null;
  /** When the open event was received, for its playhead before its mark is known. */
  openTime: number | null;
  brokenSeq: number | null;
  headSeq: number;
  floor: LedgerFloorBody | null;
  /** The window starts at the start of the readable chain. */
  atChainStart: boolean;
  /** A read of the window is on its way (shown after the shared wait). */
  loading: boolean;
  /** Nothing of the window has been read yet. */
  skeleton: boolean;
}

export interface LaneInput {
  /** The events of the window, in any order. */
  events: LedgerEventSummaryBody[];
  window: TimeWindow;
  width: number;
  openSeq: number | null;
  /** The event the last verification failed at. */
  brokenSeq: number | null;
  headSeq: number;
  floor: LedgerFloorBody | null;
  /** True when the window starts at the start of the readable chain. */
  atChainStart: boolean;
}

interface Placed {
  event: LedgerEventSummaryBody;
  t: number;
  x: number;
  lane: number;
}

const laneOf = (kind: LedgerKind): number => LANE_KINDS.indexOf(kind);
const timeOf = (e: LedgerEventSummaryBody): number => Date.parse(e.receivedAt);
const clockOf = (t: number): string => formatClockMs(new Date(t).toISOString());

/** The events with their time and, when `spread`, a place inside their millisecond by `seq`. */
function place(
  ordered: LedgerEventSummaryBody[],
  input: LaneInput,
  spread: boolean,
): Placed[] {
  const { from, to } = input.window;
  const pxPerMs = input.width / (to - from);
  const perMs = new Map<number, number>();
  if (spread) {
    for (const e of ordered) {
      const ms = timeOf(e);
      perMs.set(ms, (perMs.get(ms) ?? 0) + 1);
    }
  }
  const seen = new Map<number, number>();
  return ordered.map((event) => {
    const t = timeOf(event);
    const n = perMs.get(t) ?? 1;
    const i = seen.get(t) ?? 0;
    seen.set(t, i + 1);
    const at = spread ? t + (i + 0.5) / n : t;
    return { event, t, x: (at - from) * pxPerMs, lane: laneOf(event.kind) };
  });
}

/** The marks: events of one kind in one millisecond are one mark when they are not spread. */
function marksOf(
  placed: Placed[],
  laneHeight: number,
  group: boolean,
): LaneMark[] {
  const groups = new Map<string, Placed[]>();
  for (const p of placed) {
    const key = group ? `${p.event.kind}@${p.t}` : `seq${p.event.seq}`;
    groups.set(key, [...(groups.get(key) ?? []), p]);
  }
  return [...groups.values()].map((items) => {
    const first = items[0];
    const last = items[items.length - 1];
    if (first === undefined || last === undefined)
      throw new Error("An empty group of events");
    const { kind, redacted, hash, seq } = last.event;
    const time = clockOf(last.t);
    const erased = redacted ? ", erased" : "";
    const label =
      items.length === 1
        ? `${kind} event seq ${seq}, received ${time}${erased}`
        : `${items.length} ${kind} events received at ${time}, seq ${first.event.seq} to ${seq}. Opens seq ${seq}; zoom in to separate them.`;
    return {
      key: `m${first.event.seq}`,
      kind,
      x: first.x,
      y: RULER_PX + first.lane * laneHeight + laneHeight / 2,
      seq,
      count: items.length,
      redacted,
      hash,
      label,
    };
  });
}

/** Broken wins over the highlight of the open event. */
function linkState(broken: boolean, hot: boolean): ThreadLink["state"] {
  if (broken) return "broken";
  return hot ? "hot" : "normal";
}

/** The link of the thread from `a` (older) to `b` (newer); blocks leave and enter by their sides. */
function linkOf(
  a: Placed,
  b: Placed,
  input: LaneInput,
  laneHeight: number,
  blocks: boolean,
): ThreadLink {
  const y = (p: Placed): number =>
    RULER_PX + p.lane * laneHeight + laneHeight / 2;
  const inset = blocks ? BLOCK_W / 2 : 0;
  const x1 = a.x + inset;
  const x2 = b.x - inset;
  const mx = (x1 + x2) / 2;
  const d =
    a.lane === b.lane
      ? `M${x1} ${y(a)}L${x2} ${y(b)}`
      : `M${x1} ${y(a)}C${mx} ${y(a)} ${mx} ${y(b)} ${x2} ${y(b)}`;
  const hidden = b.event.seq - a.event.seq - 1;
  const broken = input.brokenSeq === b.event.seq;
  const hot = input.openSeq === a.event.seq || input.openSeq === b.event.seq;
  const state = linkState(broken, hot);
  let title = `Hash of ${a.event.seq} = previous hash of ${b.event.seq}`;
  if (broken) {
    title = `Broken link: verification found that the previous hash of ${b.event.seq} does not match the hash of ${a.event.seq}`;
  } else if (hidden > 0) {
    title = `${hidden} hidden ${hidden === 1 ? "event" : "events"} (#${a.event.seq + 1}–#${b.event.seq - 1}) between ${a.event.seq} and ${b.event.seq}`;
  }
  return {
    key: `l${a.event.seq}-${b.event.seq}`,
    older: a.event.seq,
    newer: b.event.seq,
    d,
    state,
    hidden,
    title,
    mid: { x: mx, y: (y(a) + y(b)) / 2 },
    olderHash: a.event.hash,
  };
}

/** True when every event in view is at least `BLOCK_GAP_PX` from the next. */
function roomForBlocks(inView: Placed[]): boolean {
  if (inView.length === 0) return false;
  return inView.every((p, i) => {
    const next = inView[i + 1];
    return next === undefined || next.x - p.x >= BLOCK_GAP_PX;
  });
}

/** Where the lanes draw each event of `input` and the thread that joins them. */
export function layoutLanes(input: LaneInput): LaneLayout {
  const { window: w, width } = input;
  const span = w.to - w.from;
  const pxPerMs = width / span;
  const spread = pxPerMs >= SPREAD_PX_PER_MS;
  const ordered = [...input.events].sort((a, b) => a.seq - b.seq);
  // Blocks need the events spread by seq, so they are tried on the spread positions first.
  const spreadPlaced = place(ordered, input, true);
  const inViewOf = (list: Placed[]): Placed[] =>
    list.filter((p) => p.x >= 0 && p.x <= width);
  const blocks = roomForBlocks(inViewOf(spreadPlaced));
  const placed = spread || blocks ? spreadPlaced : place(ordered, input, false);
  const laneHeight = blocks ? BLOCK_LANE_PX : LANE_PX;
  const inView = inViewOf(placed);
  const counts: Record<LedgerKind, number> = {
    span: 0,
    resource: 0,
    scope: 0,
  };
  for (const p of inView) counts[p.event.kind] += 1;

  const links: ThreadLink[] = [];
  placed.forEach((p, i) => {
    const next = placed[i + 1];
    if (next !== undefined) {
      links.push(linkOf(p, next, input, laneHeight, blocks));
    }
  });

  const slots = spread
    ? [...new Set(placed.map((p) => p.t))].map((t) => ({
        x: (t - w.from) * pxPerMs,
        width: pxPerMs,
      }))
    : [];

  const yOf = (p: Placed): number =>
    RULER_PX + p.lane * laneHeight + laneHeight / 2;
  const stubs: EdgeStub[] = [];
  const oldest = placed[0];
  const newest = placed[placed.length - 1];
  const floorAdjacent =
    oldest !== undefined &&
    input.floor !== null &&
    oldest.event.seq === input.floor.seq + 1;
  if (
    oldest !== undefined &&
    oldest.event.prevHash !== null &&
    !floorAdjacent &&
    !input.atChainStart &&
    oldest.x > 0
  ) {
    stubs.push({ side: "left", x: oldest.x, y: yOf(oldest), edge: 0 });
  }
  if (
    newest !== undefined &&
    newest.event.seq < input.headSeq &&
    newest.x < width
  ) {
    stubs.push({ side: "right", x: newest.x, y: yOf(newest), edge: width });
  }
  const floorStub =
    oldest !== undefined && floorAdjacent && input.floor !== null
      ? { x: oldest.x, y: yOf(oldest), floor: input.floor }
      : null;

  return {
    blocks,
    laneHeight,
    marks: marksOf(
      placed.filter((p) => p.x >= -BLOCK_W && p.x <= width + BLOCK_W),
      laneHeight,
      !spread && !blocks,
    ),
    links,
    slots,
    counts,
    stubs,
    floorStub,
    xOf: new Map(placed.map((p) => [p.event.seq, p.x])),
  };
}

/**
 * The instant the lanes draw an event at when the events of one millisecond are spread by `seq`:
 * its place inside that millisecond. Without the other events of the millisecond it is the middle.
 */
export function spreadTime(
  events: LedgerEventSummaryBody[],
  seq: number,
  ms: number,
): number {
  const same = events
    .filter((e) => timeOf(e) === ms)
    .map((e) => e.seq)
    .sort((a, b) => a - b);
  const i = same.indexOf(seq);
  return i < 0 ? ms + 0.5 : ms + (i + 0.5) / same.length;
}
