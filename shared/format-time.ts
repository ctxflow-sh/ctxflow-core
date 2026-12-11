/**
 * UTC time formatters shared by the views and by `displayName`, so server and client agree. One
 * rule for the whole UI: a time of day always carries the label `UTC`; a whole day (`15 Nov`) does not.
 * UTC (not the browser zone) keeps server and client renders equal and matches the ledger, the API and the logs.
 */

const DATE_TIME = new Intl.DateTimeFormat("en-GB", {
  timeZone: "UTC",
  day: "2-digit",
  month: "short",
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});

/** `22 Nov, 09:41 UTC` from an ISO 8601 string. */
export function formatDateTime(iso: string): string {
  return `${DATE_TIME.format(new Date(iso))} UTC`;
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

const DATE = new Intl.DateTimeFormat("en-GB", {
  timeZone: "UTC",
  day: "numeric",
  month: "short",
  year: "numeric",
});

/** `15 Nov 2026` (UTC) from an ISO 8601 string. */
export function formatDate(iso: string): string {
  return DATE.format(new Date(iso));
}
