/** UTC time formatters shared by the views and by `displayName`, so server and client agree. */

const DATE_TIME = new Intl.DateTimeFormat("en-GB", {
  timeZone: "UTC",
  day: "2-digit",
  month: "short",
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});

/** `22 Nov, 09:41` (UTC) from an ISO 8601 string. */
export function formatDateTime(iso: string): string {
  return DATE_TIME.format(new Date(iso));
}

const DAY = new Intl.DateTimeFormat("en-GB", {
  timeZone: "UTC",
  day: "numeric",
  month: "short",
});

/** `15 Nov` (UTC) from an ISO 8601 string. */
export function formatDay(iso: string): string {
  return DAY.format(new Date(iso));
}
