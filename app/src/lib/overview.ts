/**
 * The figures of Overview and Latency as the charts and tables draw them: the UTC days of a window, the values
 * per day, the models ranked by tokens and the texts of the numbers.
 */
import type {
  AnalyticsAppliedWindow as AppliedWindow,
  AnalyticsModelCallMetricsBody as ModelCallMetrics,
  AnalyticsModelLoadBody as ModelLoad,
  AnalyticsTokens as Tokens,
} from "@/generated/api/types.gen";
import type { ChartGap, DayValue } from "@/components/charts/types";
import { formatMs, formatSeconds, MS_LIVE } from "@/lib/format";

const MINUTE_MS = 60_000;
const HOUR_MS = 3_600_000;
const DAY_MS = 86_400_000;

/** A read of the page as the blocks that show it see it. */
export interface BlockRead<T> {
  /** Undefined until its first answer, and after it failed. */
  data: T | null | undefined;
  failed: boolean;
  /** Asks this read again, no other. */
  retry: () => void;
}

/** The UTC days (`YYYY-MM-DD`) that a window touches, oldest first. */
export function daysOf(window: AppliedWindow): string[] {
  const first = Math.floor(Date.parse(window.from) / DAY_MS);
  const last = Math.floor((Date.parse(window.to) - 1) / DAY_MS);
  return Array.from({ length: Math.max(0, last - first + 1) }, (_, i) =>
    new Date((first + i) * DAY_MS).toISOString().slice(0, 10),
  );
}

const dayMonth = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  timeZone: "UTC",
});

/** `18 Nov` of a UTC day. */
function dayLabel(day: string): string {
  return dayMonth.format(new Date(`${day}T00:00:00Z`));
}

/** The labels of `days`, with the year when day and month alone would repeat. */
export function dayLabels(days: string[]): string[] {
  const short = days.map(dayLabel);
  if (new Set(short).size === short.length) return short;
  return days.map((day) => `${dayLabel(day)} ${day.slice(0, 4)}`);
}

/** Length of a window in whole days, at least 1. */
export function lengthInDays(window: AppliedWindow): number {
  return Math.max(
    1,
    Math.round((Date.parse(window.to) - Date.parse(window.from)) / DAY_MS),
  );
}

/** The window of the same length that ends where `window` starts. */
export function previousWindow(window: AppliedWindow): AppliedWindow {
  const from = Date.parse(window.from);
  return {
    from: new Date(2 * from - Date.parse(window.to)).toISOString(),
    to: new Date(from).toISOString(),
  };
}

/** True when the retention floor hides the start of a window that begins at `from`. */
export function cutByRetention(from: string, floor: string | null): boolean {
  return floor !== null && Date.parse(from) < Date.parse(floor);
}

/** `+6 %` of a count against the one before; null when there is nothing to compare with. */
export function changeText(current: number, previous: number): string | null {
  if (previous <= 0) return null;
  const change = Math.round(((current - previous) / previous) * 100);
  return `${change > 0 ? "+" : ""}${change} %`;
}

/**
 * What the daily charts leave out: the units of the totals that started outside the range, on no day of it.
 * Null when there are none.
 */
export function outsideNote(turns: number, calls: number): string | null {
  const parts = [
    { n: turns, unit: "turn" },
    { n: calls, unit: "model call" },
  ]
    .filter(({ n }) => n > 0)
    .map(({ n, unit }) => `${formatCount(n)} ${unit}${n === 1 ? "" : "s"}`);
  return parts.length === 0
    ? null
    : `${parts.join(" and ")} received in this range started outside it`;
}

/** The value of each day of `days`, `fallback` for a day the API does not list. */
export function byDay<R extends { day: string }, T, F>(
  days: string[],
  rows: readonly R[],
  value: (row: R) => T,
  fallback: F,
): (T | F)[] {
  const found = new Map(rows.map((r) => [r.day, value(r)]));
  // A null of a listed day stays null: only a day that is not listed takes the fallback.
  return days.map((day) => {
    const v = found.get(day);
    return v === undefined ? fallback : v;
  });
}

/**
 * How many first days are before the first model call and are not measured, not zero: they have turns,
 * or the turns are unknown (`turnDays` null), so nothing says that they are empty.
 */
function unmeasuredLead(
  days: string[],
  turnDays: readonly { day: string }[] | null,
  callDays: readonly { day: string }[],
): number {
  const called = new Set(callDays.map((d) => d.day));
  const first = days.findIndex((day) => called.has(day));
  if (turnDays === null) return Math.max(0, first);
  const turned = new Set(turnDays.map((d) => d.day));
  return days.slice(0, Math.max(0, first)).some((day) => turned.has(day))
    ? first
    : 0;
}

/** The mark of a chart of model calls over the days before the first one; undefined without any. */
export function unmeasuredGap(
  days: string[],
  turnDays: readonly { day: string }[] | null,
  callDays: readonly { day: string }[],
): ChartGap | undefined {
  const count = unmeasuredLead(days, turnDays, callDays);
  if (count === 0) return undefined;
  // With the turns unknown, nothing says those days had any: no area over the chart.
  if (turnDays === null) return { count };
  return { count, text: `Not measured before ${dayLabels(days)[count] ?? ""}` };
}

/** A top value for an axis: the first round number at or above the largest of `values`. */
export function axisMax(values: readonly DayValue[]): number {
  const top = Math.max(0, ...values.filter((v) => typeof v === "number"));
  if (top <= 0) return 1;
  const power = 10 ** Math.floor(Math.log10(top));
  const step = [1, 2, 3, 5, 6, 10].find((s) => s * power >= top) ?? 10;
  return step * power;
}

/** `11,025`. */
export function formatCount(n: number): string {
  return n.toLocaleString("en-US");
}

const compact = new Intl.NumberFormat("en-US", {
  notation: "compact",
  maximumFractionDigits: 1,
});

/** `79.8M`. */
export function formatCompact(n: number): string {
  return compact.format(n);
}

/** `340 ms`, `4.2 s`, `6 min 40 s`, `2 h 46 min`. */
export function formatDuration(ms: number): string {
  return ms < HOUR_MS ? formatMs(ms, MS_LIVE) : formatSeconds(ms / 1000);
}

/** A mark of a duration axis: its round values from a minute on without the zero seconds, `2 min`, `4 h`. */
export function formatDurationTick(ms: number): string {
  return ms < MINUTE_MS ? formatDuration(ms) : formatSeconds(ms / 1000);
}

/** Tops of a duration axis over a minute, ms: each and its half are whole minutes or hours. */
const LONG_TOPS = [2, 4, 6, 10, 20, 30, 60, 120, 240, 360, 600, 1200, 1440].map(
  (minutes) => minutes * MINUTE_MS,
);

/** {@link axisMax} for durations: over a minute the marks are round in time, over a day in even days. */
export function durationAxisMax(values: readonly DayValue[]): number {
  const top = Math.max(0, ...values.filter((v) => typeof v === "number"));
  // Under 2 ms, or with no value at all, half of the top would read the same as the top.
  if (top <= 1) return 2;
  if (top <= MINUTE_MS) return axisMax(values);
  return (
    LONG_TOPS.find((t) => t >= top) ??
    Math.ceil(top / (2 * DAY_MS)) * 2 * DAY_MS
  );
}

/** Tokens in both directions; null when neither is measured. One that is adds nothing for the other. */
export function tokenSum(tokens: Tokens | null): number | null {
  if (tokens === null || (tokens.in === null && tokens.out === null)) {
    return null;
  }
  return (tokens.in ?? 0) + (tokens.out ?? 0);
}

/** `36K` tokens in both directions, `—` when not measured. */
export function formatTokens(tokens: Tokens | null): string {
  const sum = tokenSum(tokens);
  return sum === null ? "—" : formatCompact(sum);
}

/** The name of a model row; the provider shows only when the same model is under two. */
export function modelName(row: ModelLoad, rows: readonly ModelLoad[]): string {
  if (row.model === null) return "No model name";
  const shared = rows.filter((r) => r.model === row.model).length > 1;
  // The provider first: it is what tells the two apart when the name is cut.
  return shared && row.provider !== null
    ? `${row.provider}/${row.model}`
    : row.model;
}

/** How many models the chart of tokens names before the rest is one "Other". */
const NAMED_MODELS = 3;

/** One stack of the tokens chart: a model, or the rest of them. */
interface TokenSeries {
  key: string;
  label: string;
  values: DayValue[];
  /** 0, 1 or 2 for a named model; null for the rest. */
  rank: number | null;
}

/** Tokens per day of the models with most of them, and the rest as "Other (n)". */
export function tokenSeries(
  calls: ModelCallMetrics,
  days: string[],
): TokenSeries[] {
  const ranked = calls.models
    .map((row) => ({
      row,
      total: tokenSum(row.tokens) ?? 0,
    }))
    .filter((m) => m.total > 0)
    .sort((a, b) => b.total - a.total)
    .slice(0, NAMED_MODELS);
  // The total of the days includes the models past the ones the API lists.
  const totals = byDay(days, calls.days, (d) => tokenSum(d.tokens), 0);
  const named = ranked.map(({ row }, rank) => {
    const own = byDay(days, row.days, (d) => tokenSum(d.tokens), 0);
    return {
      key: `model-${rank}`,
      label: modelName(row, calls.models),
      // A day with no total has no value per model either.
      values: totals.map((all, i) => (all === null ? null : own[i])),
      rank,
    };
  });
  const countOn = (rows: ModelLoad["days"]) =>
    byDay(days, rows, (d) => d.calls, 0);
  const allCalls = countOn(calls.days);
  const namedCalls = ranked.map(({ row }) => countOn(row.days));
  const otherRows = calls.models.filter(
    (row) => !ranked.some((m) => m.row === row),
  );
  /** The other models have calls on the day `i` and none of them reports tokens. */
  const unreported = (i: number): boolean =>
    (allCalls[i] ?? 0) > namedCalls.reduce((n, c) => n + (c[i] ?? 0), 0) &&
    otherRows.every((row) =>
      row.days.every((d) => d.day !== days[i] || tokenSum(d.tokens) === null),
    );
  const rest = totals.map((all, i) => {
    if (all === null) return null;
    const left = all - named.reduce((n, s) => n + (s.values[i] ?? 0), 0);
    if (left > 0) return left;
    return unreported(i) ? null : 0;
  });
  if (!rest.some((v) => (v ?? 0) > 0)) return named;
  const others = calls.models.length - named.length + calls.moreModels;
  return [
    ...named,
    { key: "other", label: `Other (${others})`, values: rest, rank: null },
  ];
}
