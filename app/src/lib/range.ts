/** Validation of the dates a view reads from the URL, so a hand-edited query never reaches `toISOString()` or the API. */
import {
  dayMonthOf,
  hourMinuteOf,
  isLocalZone,
  zoneLabel,
} from "#shared/format-time";
import { z } from "zod";

const isoDateTime = z.iso.datetime({ offset: true });

/** The ISO 8601 datetime `value` when it is valid (the API's `from` / `to` format), else undefined. */
export function isoBound(value: string | undefined): string | undefined {
  return value !== undefined && isoDateTime.safeParse(value).success
    ? value
    : undefined;
}

/** True for a real calendar day written `YYYY-MM-DD` (the date inputs). */
export function isDay(value: string): boolean {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return false;
  const at = new Date(`${value}T00:00:00Z`);
  return !Number.isNaN(at.getTime()) && at.toISOString().slice(0, 10) === value;
}

const dayMonthUtc = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  timeZone: "UTC",
});

const p2 = (n: number): string => String(n).padStart(2, "0");

/** Year of an instant in the viewer's zone (UTC before hydration). */
function yearOf(at: Date, timed: boolean): number {
  if (!timed) return at.getUTCFullYear();
  return isLocalZone() ? at.getFullYear() : at.getUTCFullYear();
}

/** The calendar day `YYYY-MM-DD` of an instant in the viewer's zone (UTC before hydration). */
function dayOfInstant(at: Date): string {
  return isLocalZone()
    ? `${at.getFullYear()}-${p2(at.getMonth() + 1)}-${p2(at.getDate())}`
    : at.toISOString().slice(0, 10);
}

/** `YYYY-MM-DD` of the day after `day`. */
function nextDay(day: string): string {
  return new Date(Date.parse(`${day}T00:00:00Z`) + 86_400_000)
    .toISOString()
    .slice(0, 10);
}

/** `YYYY-MM-DD` of the day before `day`. */
function previousDay(day: string): string {
  return new Date(Date.parse(`${day}T00:00:00Z`) - 86_400_000)
    .toISOString()
    .slice(0, 10);
}

/** The instant (ISO, UTC) at which `day` starts in the viewer's zone (UTC before hydration). */
function startOfDay(day: string): string {
  const [y = 0, m = 1, d = 1] = day.split("-").map(Number);
  const at = isLocalZone()
    ? new Date(y, m - 1, d)
    : new Date(`${day}T00:00:00Z`);
  return at.toISOString().replace(".000Z", "Z");
}

/** True when `value` is an ISO instant that is the start of a day in the viewer's zone. */
function isDayStart(value: string): boolean {
  if (isoBound(value) === undefined) return false;
  const at = new Date(value);
  return at.getTime() === Date.parse(startOfDay(dayOfInstant(at)));
}

/** A time bound: neither a `YYYY-MM-DD` day nor the instant a day starts in the viewer's zone. */
function isTimeBound(value: string): boolean {
  return value !== "" && !isDay(value) && !isDayStart(value);
}

/**
 * The day a day bound names, `YYYY-MM-DD`: a `to` is the exclusive start of the next day, so it
 * names the day before it. Only for a bound that `isTimeBound` says is a day.
 */
function dayOfBound(value: string, role: BoundRole): string {
  if (value === "") return "";
  if (isDay(value)) return value;
  const day = dayOfInstant(new Date(value));
  return role === "to" ? previousDay(day) : day;
}

/** Which end of the range a bound is: a day `to` is inclusive, so the API applies the next midnight. */
type BoundRole = "from" | "to";

/**
 * The ISO instant the API applies for a bound: a day `from` is the start of that day in the viewer's
 * zone, a day `to` the start of the next one; a time goes as it is.
 */
function instantOf(value: string, role: BoundRole): string {
  if (!isDay(value)) return value;
  return startOfDay(role === "to" ? nextDay(value) : value);
}

/** The bound as the user reads it: a time as is; in a range of days, the day itself (inclusive). */
function shownDate(value: string, role: BoundRole, timed: boolean): Date {
  if (timed) return new Date(instantOf(value, role));
  if (value === "") return new Date(Number.NaN);
  return new Date(`${dayOfBound(value, role)}T00:00:00Z`);
}

/** `18 Nov`, `18 Nov 2025` or with ` 18:22` after the day (viewer's zone; the caller adds the label). */
function boundLabel(at: Date, withTime: boolean, withYear: boolean): string {
  if (Number.isNaN(at.getTime())) return "?";
  const dm = withTime ? dayMonthOf(at) : dayMonthUtc.format(at);
  const day = withYear ? `${dm} ${yearOf(at, withTime)}` : dm;
  return withTime ? `${day} ${hourMinuteOf(at)}` : day;
}

/**
 * The range as people read it: `11-18 Nov`, `18 Nov 18:22 – 18:25 CET`, `From 18 Nov`; the
 * year shows when the bounds differ in year. Null without bounds. A time range shows the instants
 * the API applies, so a day `to` reads as the start of the next day.
 */
export function rangeText(from: string, to: string): string | null {
  const text = rangeBody(from, to);
  if (text === null || !(isTimeBound(from) || isTimeBound(to))) return text;
  const at = new Date(
    instantOf(to === "" ? from : to, to === "" ? "from" : "to"),
  );
  return `${text} ${zoneLabel(at)}`;
}

/** `rangeText` without the `UTC` label of a time range. */
function rangeBody(from: string, to: string): string | null {
  if (from === "" && to === "") return null;
  const timed = isTimeBound(from) || isTimeBound(to);
  const start = shownDate(from, "from", timed);
  const end = shownDate(to, "to", timed);
  if (to === "") return `From ${boundLabel(start, timed, false)}`;
  if (from === "") return `Until ${boundLabel(end, timed, false)}`;
  const withYear = yearOf(start, timed) !== yearOf(end, timed);
  const startText = boundLabel(start, timed, withYear);
  const endText = boundLabel(end, timed, withYear);
  const [startDay = "", startHour = ""] = startText.split(/ (?=\d\d:\d\d$)/);
  const [endDay = "", endHour = ""] = endText.split(/ (?=\d\d:\d\d$)/);
  if (timed && startDay === endDay) {
    return `${startDay} ${startHour} \u2013 ${endHour}`;
  }
  if (!timed && startText === endText) return startText;
  const [startDayOfMonth = "", startMonth = ""] = startText.split(" ");
  const [endDayOfMonth = "", endMonth = ""] = endText.split(" ");
  if (!timed && !withYear && startMonth === endMonth)
    return `${startDayOfMonth}\u2013${endDayOfMonth} ${startMonth}`;
  return `${startText} \u2013 ${endText}`;
}

/** The `YYYY-MM-DD` of a date input for a day bound ("" for none); the inverse of `instantOf`. */
export function toDateInput(value: string, role: BoundRole): string {
  return value === "" || isTimeBound(value) ? "" : dayOfBound(value, role);
}

/** The bound a date input sets: the instant its day starts (a `to`: the next day starts), "" when cleared. */
export function fromDateInput(day: string, role: BoundRole): string {
  return isDay(day) ? instantOf(day, role) : "";
}

/** The value of a `datetime-local` input (viewer's zone, to the minute) for the instant the API applies; "" when none. */
export function toLocalInput(value: string, role: BoundRole): string {
  if (value === "") return "";
  const at = new Date(instantOf(value, role));
  if (Number.isNaN(at.getTime())) return "";
  if (!isLocalZone()) return at.toISOString().slice(0, 16);
  const p = (n: number): string => String(n).padStart(2, "0");
  return `${at.getFullYear()}-${p(at.getMonth() + 1)}-${p(at.getDate())}T${p(at.getHours())}:${p(at.getMinutes())}`;
}

/** Ranges of the range picker: the last 7, 30, 60 or 90 days. */
export const RANGE_PRESETS = ["7d", "30d", "60d", "90d"] as const;
export type RangePreset = (typeof RANGE_PRESETS)[number];

/** The preset every view starts with. */
export const DEFAULT_RANGE_PRESET: RangePreset = "30d";

/** Label of each preset in the picker. */
export const RANGE_PRESET_LABEL: Record<RangePreset, string> = {
  "7d": "7 d",
  "30d": "30 d",
  "60d": "60 d",
  "90d": "90 d",
};

/** Longer name of each preset, for the picker list. */
export const RANGE_PRESET_NAME: Record<RangePreset, string> = {
  "7d": "7 days",
  "30d": "30 days",
  "60d": "2 months",
  "90d": "3 months",
};

const PRESET_MS: Record<RangePreset, number> = {
  "7d": 7 * 86_400_000,
  "30d": 30 * 86_400_000,
  "60d": 60 * 86_400_000,
  "90d": 90 * 86_400_000,
};

/** The preset `value` names; null when it names none (an old `all` or `24h` included). */
export function rangePresetOf(value: unknown): RangePreset | null {
  return RANGE_PRESETS.find((p) => p === value) ?? null;
}

/** Length of a preset in ms. */
export function presetMs(preset: RangePreset): number {
  return PRESET_MS[preset];
}

/** `from` of a preset counted back from `anchorMs` (ISO 8601). */
export function presetFrom(preset: RangePreset, anchorMs: number): string {
  return new Date(anchorMs - PRESET_MS[preset]).toISOString();
}

const DAY_MS = 86_400_000;

/**
 * The range params of a link to a view that has to show what happened at `at`: the default preset when it is
 * inside, else a window from the day before it up to now, of `maxMs` at most for a view that reads no more.
 */
export function rangeQueryFor(
  at: string | null,
  maxMs = Number.POSITIVE_INFINITY,
  now = Date.now(),
): Record<string, string> {
  const then = at === null ? Number.NaN : Date.parse(at);
  if (Number.isNaN(then)) return { range: "90d" };
  if (now - then < PRESET_MS[DEFAULT_RANGE_PRESET] - DAY_MS)
    return { range: DEFAULT_RANGE_PRESET };
  const from = then - DAY_MS;
  return {
    from: new Date(from).toISOString(),
    to: new Date(Math.min(now, from + maxMs)).toISOString(),
  };
}

/** Number of calendar days from the day `from` to the day `to`, both included (`YYYY-MM-DD`); 0 when not a valid range. */
export function dayCount(from: string, to: string): number {
  if (!isDay(from) || !isDay(to)) return 0;
  const days =
    (Date.parse(`${to}T00:00:00Z`) - Date.parse(`${from}T00:00:00Z`)) /
    86_400_000;
  return days < 0 ? 0 : days + 1;
}

/** The applied range of a data view as people read it, in the viewer's zone; the server label when it has no bounds. */
export function appliedRangeText(range: {
  from: string | null;
  to: string | null;
  label: string;
}): string {
  return rangeText(range.from ?? "", range.to ?? "") ?? range.label;
}

/** The range inside a sentence: `the last 90 days` for a preset, the dates for a custom range. */
export function rangePhrase(
  preset: RangePreset | "custom",
  range: { from: string; to: string },
): string {
  if (preset === "custom") {
    return rangeText(range.from, range.to) ?? "this range";
  }
  return `the last ${presetMs(preset) / 86_400_000} days`;
}
