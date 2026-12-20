/**
 * Pure helpers of the ledger timeline: the visible window of time (clamp, zoom, pan, resize), the
 * ruler (ticks and labels), the texts of the bar and the overview bars. Times are epoch
 * milliseconds; a window can be narrower than one millisecond, so its ends are not integers.
 */
import {
  dayMonthOf,
  formatClockMs,
  isLocalZone,
  zoneLabel,
} from "#shared/format-time";

/** A span of time: `from` inclusive, `to` exclusive. */
export interface TimeWindow {
  from: number;
  to: number;
}

/** The narrowest window: far below the millisecond the API stores. */
export const MIN_SPAN_MS = 0.05;
/** The lanes draw each event up to this many in the window (the page size limit of the API). */
export const DENSE_LIMIT = 100;

const SECOND = 1000;
const MINUTE = 60 * SECOND;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

/** The steps of the ruler, from one millisecond to five days. */
const STEPS: readonly number[] = [
  1,
  2,
  5,
  10,
  20,
  50,
  100,
  200,
  500,
  SECOND,
  2 * SECOND,
  5 * SECOND,
  10 * SECOND,
  15 * SECOND,
  30 * SECOND,
  MINUTE,
  2 * MINUTE,
  5 * MINUTE,
  10 * MINUTE,
  15 * MINUTE,
  30 * MINUTE,
  HOUR,
  2 * HOUR,
  3 * HOUR,
  6 * HOUR,
  12 * HOUR,
  DAY,
  2 * DAY,
  5 * DAY,
];

const spanOf = (w: TimeWindow): number => w.to - w.from;

/** `w` moved inside `range`, and no wider than it. */
export function clampWindow(w: TimeWindow, range: TimeWindow): TimeWindow {
  const span = Math.min(Math.max(spanOf(w), MIN_SPAN_MS), spanOf(range));
  const from = Math.min(Math.max(w.from, range.from), range.to - span);
  return { from, to: from + span };
}

/** `w` scaled by `factor` (below 1 zooms in) around `anchor`, which keeps its place in the view. */
export function zoomWindow(
  w: TimeWindow,
  factor: number,
  anchor: number,
  range: TimeWindow,
): TimeWindow {
  const span = spanOf(w);
  const next = Math.min(Math.max(span * factor, MIN_SPAN_MS), spanOf(range));
  const share = span === 0 ? 0.5 : (anchor - w.from) / span;
  let from = anchor - share * next;
  // Narrower than a millisecond: stay inside the one under the anchor, so the window is "inside" it.
  if (next < 1) {
    const ms = Math.floor(anchor);
    from = Math.min(Math.max(from, ms), ms + 1 - next);
  }
  return clampWindow({ from, to: from + next }, range);
}

/** `w` moved by `delta` ms. */
export function panWindow(
  w: TimeWindow,
  delta: number,
  range: TimeWindow,
): TimeWindow {
  return clampWindow({ from: w.from + delta, to: w.to + delta }, range);
}

/** `w` with the same span, centred at `at`. */
export function centreWindow(
  w: TimeWindow,
  at: number,
  range: TimeWindow,
): TimeWindow {
  const half = spanOf(w) / 2;
  return clampWindow({ from: at - half, to: at + half }, range);
}

/** `w` with one end moved to `at` and the other fixed; it never gets narrower than the minimum. */
export function resizeWindow(
  w: TimeWindow,
  side: "from" | "to",
  at: number,
  range: TimeWindow,
): TimeWindow {
  if (side === "from") {
    const from = Math.min(Math.max(at, range.from), w.to - MIN_SPAN_MS);
    return { from, to: w.to };
  }
  const to = Math.max(Math.min(at, range.to), w.from + MIN_SPAN_MS);
  return { from: w.from, to };
}

/** True when `at` is in the middle `share` of the window (the rest is the edge a mark is too near to). */
export function inMiddle(w: TimeWindow, at: number, share = 0.88): boolean {
  const margin = (spanOf(w) * (1 - share)) / 2;
  return at >= w.from + margin && at <= w.to - margin;
}

/** The window the page opens with around an event: 18 minutes before it and 2 after. */
export function initialWindow(at: number, range: TimeWindow): TimeWindow {
  return clampWindow({ from: at - 18 * MINUTE, to: at + 2 * MINUTE }, range);
}

/** A window of the lanes as the API takes it: whole milliseconds, never empty. */
export function queryBounds(w: TimeWindow): { from: string; to: string } {
  const from = Math.floor(w.from);
  const to = Math.max(Math.ceil(w.to), from + 1);
  return {
    from: new Date(from).toISOString(),
    to: new Date(to).toISOString(),
  };
}

/** Offset of the active zone from UTC at `at`, ms. */
function zoneOffset(at: number): number {
  return isLocalZone() ? -new Date(at).getTimezoneOffset() * MINUTE : 0;
}

/** The step of the ruler: the smallest one with at least `minPx` between two ticks. */
export function tickStep(spanMs: number, widthPx: number, minPx = 90): number {
  const pxPerMs = widthPx / Math.max(spanMs, MIN_SPAN_MS);
  return STEPS.find((s) => s * pxPerMs >= minPx) ?? DAY * 5;
}

/** The times in `w` that are a multiple of `step` in the active zone, at most `limit`. */
export function ticksOf(w: TimeWindow, step: number, limit = 400): number[] {
  const out: number[] = [];
  const off = zoneOffset(w.from);
  let t = Math.ceil((w.from + off) / step) * step - off;
  while (t < w.to && out.length < limit) {
    out.push(t);
    t += step;
  }
  return out;
}

/** The label of a tick: milliseconds below a second, then clock times, then the day. */
export function tickLabel(t: number, step: number): string {
  if (step >= DAY) return dayMonthOf(new Date(t));
  const clock = formatClockMs(new Date(t).toISOString());
  if (step < SECOND) return clock;
  return step < MINUTE ? clock.slice(0, 8) : clock.slice(0, 5);
}

/** A number with at most one decimal (two under 1): `0.05`, `2.5`, `20`. */
function plain(value: number): string {
  let digits = 0;
  if (value < 1) digits = 2;
  else if (value < 10) digits = 1;
  return String(Number(value.toFixed(digits)));
}

/** A length of time for the bar: `0.05 ms`, `500 ms`, `5 s`, `20 min`, `1.5 h`, `2 d`. */
function formatSpan(ms: number): string {
  if (ms < SECOND) return `${plain(ms)} ms`;
  if (ms < MINUTE) return `${plain(ms / SECOND)} s`;
  if (ms < HOUR) return `${plain(ms / MINUTE)} min`;
  if (ms < DAY) return `${plain(ms / HOUR)} h`;
  return `${plain(ms / DAY)} d`;
}

/** Pixels per millisecond from which the events of one millisecond are spread by `seq`. */
export const SPREAD_PX_PER_MS = 6;

/** "5 s per mark, 20 min shown", with the note that the events of a millisecond are spread at the deepest zoom. */
export function scaleLabel(w: TimeWindow, widthPx: number): string {
  const span = spanOf(w);
  const step = tickStep(span, widthPx);
  const base = `${formatSpan(step)} per mark, ${formatSpan(span)} shown`;
  return widthPx / span >= SPREAD_PX_PER_MS
    ? `${base}, events of one millisecond spread by seq`
    : base;
}

/** The clock of an instant: seconds below the minute-wide windows show milliseconds too. */
function clockOf(t: number, withMs: boolean): string {
  const clock = formatClockMs(new Date(t).toISOString());
  return withMs ? clock : clock.slice(0, 8);
}

/** "22 Nov, 09:41:02 to 09:43:10 CET"; "Inside 22 Nov, 09:41:02.123 CET" within one millisecond. */
export function rangeLabel(w: TimeWindow): string {
  const zone = zoneLabel(new Date(w.from));
  const day = dayMonthOf(new Date(w.from));
  if (spanOf(w) < 1 && Math.floor(w.from) === Math.floor(w.to - 0.002)) {
    return `Inside ${day}, ${clockOf(w.from, true)} ${zone}`;
  }
  const withMs = spanOf(w) < MINUTE;
  const endDay = dayMonthOf(new Date(w.to));
  const end =
    endDay === day
      ? clockOf(w.to, withMs)
      : `${endDay}, ${clockOf(w.to, withMs)}`;
  return `${day}, ${clockOf(w.from, withMs)} to ${end} ${zone}`;
}

/** One tick of the overview axis. */
export interface AxisTick {
  /** Position in the range, 0 to 1. */
  at: number;
  label: string;
}

/** The axis of the overview: a date every 5 days; a range under ten days gets the ruler steps instead. */
export function overviewTicks(range: TimeWindow): AxisTick[] {
  const span = spanOf(range);
  if (span <= 0) return [];
  const toTick = (t: number, step: number): AxisTick => ({
    at: (t - range.from) / span,
    label: tickLabel(t, step),
  });
  if (span < 10 * DAY) {
    const step = STEPS.find((s) => span / s <= 6) ?? 5 * DAY;
    return ticksOf(range, step).map((t) => toTick(t, step));
  }
  const off = zoneOffset(range.from);
  const first = Math.floor((range.from + off) / DAY) * DAY - off;
  const ticks: AxisTick[] = [];
  for (let t = first; t < range.to; t += 5 * DAY) {
    if (t >= range.from) ticks.push(toTick(t, DAY));
  }
  return ticks;
}

/** Height of an overview bar in percent: the square root of the count over the maximum, at least 4 % when not empty. */
export function barHeight(events: number, max: number): number {
  if (events <= 0 || max <= 0) return 0;
  return Math.max(4, Math.sqrt(events / max) * 100);
}
