/** Layout of received spans on a relative elapsed axis (execution Gantt). */

/** The timing fields of a span that the layout reads. */
export interface SpanTiming {
  startedAt: string | null;
  endedAt: string | null;
  durationMs: number | null;
}

/** How a span shows on the axis: a measured bar, a zero-duration instant, or no plot at all. */
type TimelineMark = "bar" | "instant" | "unavailable";

interface TimelineRow<T extends SpanTiming> {
  span: T;
  mark: TimelineMark;
  /** Start, in ms after the origin; null when the timing is unavailable. */
  offsetMs: number | null;
  /** Left edge, percent of the axis, in [0, 100]. */
  leftPct: number;
  /** Width, percent of the axis, in [0, 100 - leftPct]. */
  widthPct: number;
}

export interface Timeline<T extends SpanTiming> {
  /** Earliest valid start (ISO 8601), or null when no span has valid timing. */
  origin: string | null;
  /** Real elapsed time from the origin to the latest valid end; 0 when there is none. */
  extentMs: number;
  /** Rows with valid timing first, by start then longest first; unavailable rows last. */
  rows: TimelineRow<T>[];
}

const clampPct = (value: number): number =>
  Number.isFinite(value) ? Math.min(100, Math.max(0, value)) : 0;

/**
 * The start in epoch ms of a span whose timing is complete and consistent, else null.
 * The width comes from `durationMs` (sub-ms precision), never from subtracting the endpoints.
 */
function validStart(span: SpanTiming): number | null {
  if (span.startedAt === null || span.endedAt === null) return null;
  const start = Date.parse(span.startedAt);
  const end = Date.parse(span.endedAt);
  const duration = span.durationMs;
  if (!Number.isFinite(start) || !Number.isFinite(end) || end < start)
    return null;
  if (duration === null || !Number.isFinite(duration) || duration < 0)
    return null;
  return start;
}

/** Places each span on an axis relative to the earliest valid start of the set. */
export function spanTimeline<T extends SpanTiming>(spans: T[]): Timeline<T> {
  const timed: { span: T; start: number; duration: number }[] = [];
  const untimed: T[] = [];
  for (const span of spans) {
    const start = validStart(span);
    if (start === null || span.durationMs === null) untimed.push(span);
    else timed.push({ span, start, duration: span.durationMs });
  }
  timed.sort((a, b) => a.start - b.start || b.duration - a.duration);
  const first = timed[0];
  const originMs = first ? first.start : 0;
  let extentMs = 0;
  for (const item of timed)
    extentMs = Math.max(extentMs, item.start - originMs + item.duration);
  // An all-zero trace still needs a nonzero layout denominator; its label stays 0.
  const scale = extentMs > 0 ? extentMs : 1;
  const rows: TimelineRow<T>[] = timed.map(({ span, start, duration }) => {
    const offsetMs = start - originMs;
    const leftPct = clampPct((offsetMs / scale) * 100);
    return {
      span,
      mark: duration === 0 ? "instant" : "bar",
      offsetMs,
      leftPct,
      widthPct: Math.min(clampPct((duration / scale) * 100), 100 - leftPct),
    };
  });
  for (const span of untimed)
    rows.push({
      span,
      mark: "unavailable",
      offsetMs: null,
      leftPct: 0,
      widthPct: 0,
    });
  return {
    origin: first ? new Date(originMs).toISOString() : null,
    extentMs,
    rows,
  };
}

/** Elapsed time for axis and row labels: `0.250 ms`, `12.50 ms`, `1.24 s`. */
export function formatElapsed(ms: number): string {
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)} s`;
  if (ms > 0 && ms < 1) return `${ms.toFixed(3)} ms`;
  return `${ms.toFixed(2)} ms`;
}

/** A tick of the elapsed axis: where it sits (percent), its label and how the label hangs from it. */
export interface AxisTick {
  pct: number;
  label: string;
  /** Tailwind class that keeps the label inside the axis at both ends. */
  shift: string;
}

const TICK_SHIFT: Record<number, string> = {
  0: "",
  100: "-translate-x-full",
};

/** Ticks along the elapsed extent at `pcts` (default start, middle, end); a single 0 when nothing elapsed. */
export function axisTicks(
  extentMs: number,
  pcts: readonly number[] = [0, 50, 100],
): AxisTick[] {
  const marks = extentMs > 0 ? pcts : [0];
  return marks.map((pct) => ({
    pct,
    label: formatElapsed((extentMs * pct) / 100),
    shift: TICK_SHIFT[pct] ?? "-translate-x-1/2",
  }));
}

/** Duration label of a span row: its elapsed time, or a dash when it has none. */
export function durationLabel(span: { durationMs: number | null }): string {
  return span.durationMs === null ? "—" : formatElapsed(span.durationMs);
}
