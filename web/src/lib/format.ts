/** Display helpers for the data views. Every time of day renders in the viewer's zone and says which (see `#shared/format-time`). */

import { displayName } from "#shared/display-name";
import type { VersionFacts } from "#shared/lineage";

export { formatClock, formatDateTime, formatDay } from "#shared/format-time";

/**
 * The visible label of a version (`v3`, `v2 · 18 Nov`, `no version`): the declared value as the
 * span or the observer sent it, and the facts of its place in the series the ingestion read.
 * `searched`: the series was looked up, so no facts means the ingestion never read the value.
 */
export function versionLabel(
  declared: string | null,
  facts: VersionFacts | null,
  searched: boolean,
): string {
  return displayName({
    kind: "version",
    declared,
    versionOrdinal: facts?.versionOrdinal ?? null,
    searched,
    firstSeenAt: facts?.firstSeenAt ?? null,
  }).label;
}

/** Milliseconds between two ISO 8601 times; null when either is missing. */
function msBetween(from: string | null, to: string | null): number | null {
  if (from === null || to === null) return null;
  return new Date(to).getTime() - new Date(from).getTime();
}

/** `1.2 s` or `340 ms` between two ISO 8601 times; null when either is missing. */
function formatDuration(from: string | null, to: string | null): string | null {
  const ms = msBetween(from, to);
  if (ms === null) return null;
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)} s` : `${ms} ms`;
}

/**
 * Time between two ISO 8601 times for a row: `340 ms` or `1.2 s` below a minute, then
 * `formatSeconds` (`6 min`, `1 h 5 min`). Null when either is missing or `to` is before `from`.
 */
export function formatSpan(
  from: string | null,
  to: string | null,
): string | null {
  const ms = msBetween(from, to);
  if (ms === null || ms < 0) return null;
  return ms < 60_000 ? formatDuration(from, to) : formatSeconds(ms / 1000);
}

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

/** Mark of a span status, or null: only a failed call (`error`) is marked; `ok` and `unset` are not. */
export function statusLabel(status: string | null): string | null {
  return status === "error" ? "Failed" : null;
}

/** Tooltip of the mark of a span status; undefined when it has no mark. */
export function statusHint(status: string | null): string | undefined {
  return status === "error" ? "The call ended with status error." : undefined;
}

/** `42 s`, `6 min`, `2 h 14 min`, `3 d 4 h` from a number of seconds (rounded, two units at most). */
function formatSeconds(seconds: number): string {
  const s = Math.round(seconds);
  if (s < 60) return `${s} s`;
  const min = Math.floor(s / 60);
  if (min < 60) return `${min} min`;
  const h = Math.floor(min / 60);
  if (h < 24) return min % 60 === 0 ? `${h} h` : `${h} h ${min % 60} min`;
  const d = Math.floor(h / 24);
  return h % 24 === 0 ? `${d} d` : `${d} d ${h % 24} h`;
}

/** `1 step`, `2 steps`; pass `many` for an irregular plural. */
export function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}
