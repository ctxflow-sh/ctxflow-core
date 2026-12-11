/**
 * Time formatters shared by the views and by `displayName`. One rule for the whole UI: a time of
 * day shows in the viewer's time zone with a short zone label (`09:41 CET`). The server does not
 * know the zone, so the server render and the first client render use UTC and say `UTC`; once the
 * app is mounted (`markClientZone`) the same calls, which read a reactive flag, render local time.
 * Whole days (`15 Nov`) are UTC days: the API buckets and the date inputs of the range picker are
 * UTC days.
 */
import { ref } from "vue";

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
  return formatter("dayMonth", { day: "numeric", month: "short" }).format(at);
}
/** `09:41` of an instant in the active zone. */
export function hourMinuteOf(at: Date): string {
  return formatter("hourMinute", {
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).format(at);
}

/** `22 Nov, 09:41 CET` from an ISO 8601 string. */
export function formatDateTime(iso: string): string {
  const at = new Date(iso);
  const text = formatter("dateTime", {
    day: "2-digit",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).format(at);
  return `${text} ${zoneLabel(at)}`;
}

/** Hours, minutes and seconds in the active zone, with the fraction of a second when present: `09:46:41.2 CET`. */
export function formatClock(iso: string): string {
  const at = new Date(iso);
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

const DAY = new Intl.DateTimeFormat("en-GB", {
  timeZone: "UTC",
  day: "numeric",
  month: "short",
});

/** `15 Nov` (UTC day) from an ISO 8601 string. */
export function formatDay(iso: string): string {
  return DAY.format(new Date(iso));
}

const DATE = new Intl.DateTimeFormat("en-GB", {
  timeZone: "UTC",
  day: "numeric",
  month: "short",
  year: "numeric",
});

/** `15 Nov 2026` (UTC day) from an ISO 8601 string. */
export function formatDate(iso: string): string {
  return DATE.format(new Date(iso));
}
