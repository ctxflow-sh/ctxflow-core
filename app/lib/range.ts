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

/** `18 Nov` or `18 Nov 18:22` (UTC) of a day or an ISO bound. */
function boundLabel(value: string, withTime: boolean): string {
  const at = new Date(isDay(value) ? `${value}T00:00:00Z` : value);
  if (Number.isNaN(at.getTime())) return value;
  const day = dayMonth.format(at);
  return withTime ? `${day} ${hourMinute.format(at)}` : day;
}

/** The range as people read it: `11-18 Nov`, `18 Nov 18:22 - 18:25` (UTC), `From 18 Nov`; null without bounds. */
export function rangeText(from: string, to: string): string | null {
  if (from === "" && to === "") return null;
  const timed = isTimeBound(from) || isTimeBound(to);
  if (to === "") return `From ${boundLabel(from, timed)}`;
  if (from === "") return `Until ${boundLabel(to, timed)}`;
  const start = boundLabel(from, timed);
  const end = boundLabel(to, timed);
  const [startDay = "", startHour = ""] = start.split(/ (?=\d\d:\d\d$)/);
  const [endDay = "", endHour = ""] = end.split(/ (?=\d\d:\d\d$)/);
  if (timed && startDay === endDay)
    return `${startDay} ${startHour} \u2013 ${endHour}`;
  if (!timed && start === end) return start;
  const [d1 = "", m1 = ""] = start.split(" ");
  const [d2 = "", m2 = ""] = end.split(" ");
  if (!timed && m1 === m2) return `${d1}\u2013${d2} ${m1}`;
  return `${start} \u2013 ${end}`;
}

/** The value of a `datetime-local` input (UTC, to the minute) for an ISO bound or a day; "" when none. */
export function toLocalInput(value: string): string {
  if (value === "") return "";
  const iso = isDay(value) ? `${value}T00:00:00Z` : value;
  const at = new Date(iso);
  return Number.isNaN(at.getTime()) ? "" : at.toISOString().slice(0, 16);
}

/** The ISO bound of a `datetime-local` value read as UTC; "" for an empty input. */
export function fromLocalInput(value: string): string {
  return value === "" ? "" : `${value}:00Z`;
}
