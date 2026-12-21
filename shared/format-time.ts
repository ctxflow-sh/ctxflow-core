/**
 * Time formatters shared by the views and by `displayName`. One rule for the whole UI: a time of
 * day shows in the viewer's time zone with a short zone label (`09:41 CET`). The app does not
 * know the zone before it is mounted, so the first render uses UTC and says `UTC`; once the
 * app is mounted (`markClientZone`) the same calls, which read a reactive flag, render local time.
 * Whole days (`15 Nov`) are days of the same zone, and a day filter sends the instants that day
 * starts and ends in it. Only the API's daily buckets stay UTC days, and say so.
 */
import { ref } from "vue";

/** What a formatter returns for an empty or invalid time instead of throwing. */
const NO_TIME = "—";

const localZone = ref(false);

/** Switches every time-of-day formatter to the viewer's zone; called once, after the app mounts. */
export function markClientZone(): void {
  localZone.value = true;
}

/** True when times render in the viewer's zone (after mount), false for UTC. */
export function isLocalZone(): boolean {
  return localZone.value;
}

/** The IANA zone the formatters use: `undefined` is the viewer's zone, `"UTC"` before mount. */
function activeZone(): "UTC" | undefined {
  return localZone.value ? undefined : "UTC";
}

const cache = new Map<string, Intl.DateTimeFormat>();

/** A cached `en-GB` formatter for the active zone. */
function formatter(
  key: string,
  options: Intl.DateTimeFormatOptions,
): Intl.DateTimeFormat {
  const zone = activeZone();
  const id = `${key}|${zone ?? "local"}`;
  let f = cache.get(id);
  if (f === undefined) {
    f = new Intl.DateTimeFormat("en-GB", { ...options, timeZone: zone });
    cache.set(id, f);
  }
  return f;
}

/** Short zone label of the active zone at `at`: `UTC`, `CET`, `GMT+9`. */
export function zoneLabel(at: Date): string {
  return (
    formatter("zone", { timeZoneName: "short" })
      .formatToParts(at)
      .find((p) => p.type === "timeZoneName")?.value ?? "UTC"
  );
}

/** `22 Nov` of an instant in the active zone. */
export function dayMonthOf(at: Date): string {
  return formatDay(at.toISOString());
}
/** `09:41` of an instant in the active zone. */
export function hourMinuteOf(at: Date): string {
  return formatter("hourMinute", {
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).format(at);
}

/** `22 Nov, 09:41 CET` from an ISO 8601 string (`22 Nov, 09:41` without the zone); `—` for an empty or invalid one. */
export function formatDateTime(iso: string, withZone = true): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return NO_TIME;
  const text = formatter("dateTime", {
    day: "2-digit",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).format(at);
  return withZone ? `${text} ${zoneLabel(at)}` : text;
}

/** Hours, minutes and seconds in the active zone, with the fraction of a second when present: `09:46:41.2 CET`; `—` for an empty or invalid time. */
export function formatClock(iso: string): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return NO_TIME;
  const base = formatter("clock", {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hourCycle: "h23",
  }).format(at);
  const ms = at.getUTCMilliseconds();
  const frac = ms === 0 ? "" : (ms / 1000).toString().slice(1);
  return `${base}${frac} ${zoneLabel(at)}`;
}

/** `15 Nov` from an ISO 8601 string: the day in the viewer's zone (UTC before hydration); `—` for an empty or invalid one. */
export function formatDay(iso: string): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return NO_TIME;
  return formatter("day", { day: "numeric", month: "short" }).format(at);
}

/** `15 Nov 2026` from an ISO 8601 string: the day in the viewer's zone (UTC before hydration); `—` for an empty or invalid one. */
export function formatDate(iso: string): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return NO_TIME;
  return formatter("date", {
    day: "numeric",
    month: "short",
    year: "numeric",
  }).format(at);
}

/** `09:46:41.123` of an instant in the active zone, always with milliseconds; `—` for an empty or invalid time. */
export function formatClockMs(iso: string): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return NO_TIME;
  return formatter("clockMs", {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    fractionalSecondDigits: 3,
    hourCycle: "h23",
  })
    .format(at)
    .replace(",", ".");
}

/** `15 Nov 2026, 09:46:41.123 CET` of an instant in the active zone; `—` for an empty or invalid time. */
export function formatTimestampMs(iso: string): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return NO_TIME;
  return `${formatDate(iso)}, ${formatClockMs(iso)} ${zoneLabel(at)}`;
}
