/** Validation of the dates a view reads from the URL, so a hand-edited query never reaches `toISOString()` or the API. */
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

const dayMonth = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  timeZone: "UTC",
});
const hourMinute = new Intl.DateTimeFormat("en-GB", {
  hour: "2-digit",
  minute: "2-digit",
  timeZone: "UTC",
});

/** A range bound is a time (a full ISO value, from Usage) rather than a day (the date inputs). */
export function isTimeBound(value: string): boolean {
  return value !== "" && !isDay(value);
}

const DAY_MS = 24 * 60 * 60 * 1000;

/** The exclusive upper bound of an inclusive day: the start of the next day, as an ISO time. */
function endOfDay(day: string): string {
  return new Date(Date.parse(`${day}T00:00:00Z`) + DAY_MS).toISOString();
}

/** Which end of the range a bound is: a day `to` is inclusive, so the API applies the next midnight. */
export type BoundRole = "from" | "to";

/** The ISO time the API applies for a bound: a day `from` its start, a day `to` the start of the next day. */
export function instantOf(value: string, role: BoundRole): string {
  if (!isDay(value)) return value;
  return role === "to" ? endOfDay(value) : `${value}T00:00:00Z`;
}

/** The bound as the user reads it: a time as is; in a range of days, the day itself (inclusive). */
function shownDate(value: string, role: BoundRole, timed: boolean): Date {
  if (timed) return new Date(instantOf(value, role));
  return new Date(`${value}T00:00:00Z`);
}

/** `18 Nov`, `18 Nov 2025` or with ` 18:22` (UTC; the caller adds the label) after the day. */
function boundLabel(at: Date, withTime: boolean, withYear: boolean): string {
  if (Number.isNaN(at.getTime())) return "?";
  const day = withYear
    ? `${dayMonth.format(at)} ${at.getUTCFullYear()}`
    : dayMonth.format(at);
  return withTime ? `${day} ${hourMinute.format(at)}` : day;
}

/**
 * The range as people read it: `11-18 Nov`, `18 Nov 18:22 – 18:25 UTC`, `From 18 Nov`; the
 * year shows when the bounds differ in year. Null without bounds. A time range shows the instants
 * the API applies, so a day `to` reads as the start of the next day.
 */
export function rangeText(from: string, to: string): string | null {
  const text = rangeBody(from, to);
  return text !== null && (isTimeBound(from) || isTimeBound(to))
    ? `${text} UTC`
    : text;
}

/** `rangeText` without the `UTC` label of a time range. */
function rangeBody(from: string, to: string): string | null {
  if (from === "" && to === "") return null;
  const timed = isTimeBound(from) || isTimeBound(to);
  const start = shownDate(from, "from", timed);
  const end = shownDate(to, "to", timed);
  if (to === "") return `From ${boundLabel(start, timed, false)}`;
  if (from === "") return `Until ${boundLabel(end, timed, false)}`;
  const withYear = start.getUTCFullYear() !== end.getUTCFullYear();
  const startText = boundLabel(start, timed, withYear);
  const endText = boundLabel(end, timed, withYear);
  const [startDay = "", startHour = ""] = startText.split(/ (?=\d\d:\d\d$)/);
  const [endDay = "", endHour = ""] = endText.split(/ (?=\d\d:\d\d$)/);
  if (timed && startDay === endDay) {
    return `${startDay} ${startHour} \u2013 ${endHour}`;
  }
  if (!timed && startText === endText) return startText;
  const [d1 = "", m1 = ""] = startText.split(" ");
  const [d2 = "", m2 = ""] = endText.split(" ");
  if (!timed && !withYear && m1 === m2) return `${d1}\u2013${d2} ${m1}`;
  return `${startText} \u2013 ${endText}`;
}

/** The value of a `datetime-local` input (UTC, to the minute) for the instant the API applies; "" when none. */
export function toLocalInput(value: string, role: BoundRole): string {
  if (value === "") return "";
  const at = new Date(instantOf(value, role));
  return Number.isNaN(at.getTime()) ? "" : at.toISOString().slice(0, 16);
}

/** The ISO bound of a `datetime-local` value read as UTC; "" for an empty input. */
export function fromLocalInput(value: string): string {
  return value === "" ? "" : `${value}:00Z`;
}

/** Ranges of the range picker: the last 24 hours, 7 or 30 days, or all time (no bounds). */
export const RANGE_PRESETS = ["24h", "7d", "30d", "all"] as const;
export type RangePreset = (typeof RANGE_PRESETS)[number];

/** Label of each preset in the picker. */
export const RANGE_PRESET_LABEL: Record<RangePreset, string> = {
  "24h": "24 h",
  "7d": "7 d",
  "30d": "30 d",
  all: "All time",
};

const PRESET_MS: Record<RangePreset, number | null> = {
  "24h": 86_400_000,
  "7d": 7 * 86_400_000,
  "30d": 30 * 86_400_000,
  all: null,
};

/** The preset `value` names; null when it names none. */
export function rangePresetOf(value: unknown): RangePreset | null {
  return RANGE_PRESETS.find((p) => p === value) ?? null;
}

/** Length of a preset in ms; null for all time. */
export function presetMs(preset: RangePreset): number | null {
  return PRESET_MS[preset];
}

/** `from` of a preset counted back from `anchorMs` (ISO 8601); undefined for all time. */
export function presetFrom(
  preset: RangePreset,
  anchorMs: number,
): string | undefined {
  const ms = PRESET_MS[preset];
  return ms === null ? undefined : new Date(anchorMs - ms).toISOString();
}
