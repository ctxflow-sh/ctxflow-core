/** Display helpers for the data views. Every time of day renders in the viewer's zone and says which (see `#shared/format-time`). */

export { formatDate, formatDateTime, formatDay } from "#shared/format-time";

/**
 * Time left until an ISO 8601 purge time: `6 days left`, `5 hours left`, `Purge due`. Rounds up, so
 * "1 day left" means less than 24 hours but more than none; null `now` (before mount) gives null.
 */
export function formatTimeLeft(iso: string, now: number | null): string | null {
  if (now === null) return null;
  const ms = new Date(iso).getTime() - now;
  if (ms <= 0) return "Purge due";
  const hours = Math.ceil(ms / 3_600_000);
  if (hours < 24) return `${hours} ${hours === 1 ? "hour" : "hours"} left`;
  const days = Math.ceil(ms / 86_400_000);
  return `${days} ${days === 1 ? "day" : "days"} left`;
}

/** `1 step`, `2 steps`; pass `many` for an irregular plural. */
export function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}
