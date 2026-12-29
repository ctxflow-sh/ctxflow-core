/** Display helpers for the data views. Every time of day renders in the viewer's zone and says which (see `#shared/format-time`). */

import { displayName, type DisplayName } from "#shared/display-name";
import type { AnalyticsVersionFacts as VersionFacts } from "@/generated/api/types.gen";

export {
  formatClock,
  formatDate,
  formatDateTime,
  formatDay,
} from "#shared/format-time";

/** One day in milliseconds. */
export const DAY_MS = 86_400_000;

/** `18 Nov`: the day and month of an instant, in UTC. */
export const UTC_DAY_MONTH = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  timeZone: "UTC",
});

/** `18 Nov 2026`: the date of an instant, in UTC. */
export const UTC_DATE = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  year: "numeric",
  timeZone: "UTC",
});

/** `11,025`: a whole number with thousands separators. */
export function formatCount(n: number): string {
  return n.toLocaleString("en-US");
}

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

/** The name of an agent as the pages show it: its name, else its declared id; "Unknown agent" when there is none. */
export function agentLabel(
  agent: { id: string; name: string | null } | null,
): string {
  return agent?.name ?? agent?.id ?? "Unknown agent";
}

/** The visible name of a document: its declared title, else its `source_id`. */
export function documentName(
  sourceTitle: string | null,
  sourceId: string | null,
): DisplayName {
  return displayName({ kind: "document", sdkTitle: sourceTitle, sourceId });
}

/** Classes of a document name: mono only when it is the derived `source_id`. */
export function documentNameClass(name: DisplayName): string {
  return name.origin === "derived" ? "font-mono text-[13px]" : "text-sm";
}

/** Milliseconds between two ISO 8601 times; null when either is missing, empty or invalid. */
function msBetween(from: string | null, to: string | null): number | null {
  if (from === null || to === null) return null;
  const ms = new Date(to).getTime() - new Date(from).getTime();
  return Number.isNaN(ms) ? null : ms;
}

/** How `formatMs` writes a duration; every field is optional. */
export interface MsOptions {
  /** Decimals of a value in seconds (default 1). */
  seconds?: number;
  /** Below one second: decimals of the milliseconds, or `"round"` for whole ones; omitted prints the number as it is. */
  millis?: number | "round";
  /** Decimals of a value between 0 and 1 ms (default: as `millis`). */
  subMillis?: number;
  /** From a minute on write `2 min 5 s`. */
  minutes?: boolean;
}

/** Elapsed time of a timeline: `0.25 ms`, `12.5 ms`, `775 ms`, `1.24 s` (trailing zeros are dropped). */
export const MS_ELAPSED: MsOptions = { seconds: 2, millis: 2, subMillis: 3 };

/** Time of a live trace: `340 ms`, `1.2 s`, `2 min 5 s`. */
export const MS_LIVE: MsOptions = { millis: "round", minutes: true };

/** A duration in milliseconds for people: `340 ms` or `1.2 s`; `options` change the digits (at most) and the minutes. */
export function formatMs(ms: number, options: MsOptions = {}): string {
  const { seconds = 1, millis, subMillis = millis, minutes = false } = options;
  if (minutes && ms >= 60_000) {
    const s = Math.round(ms / 1000);
    return `${Math.floor(s / 60)} min ${s % 60} s`;
  }
  if (ms >= 1000) return `${Number((ms / 1000).toFixed(seconds))} s`;
  const digits = ms > 0 && ms < 1 ? subMillis : millis;
  if (digits === undefined) return `${ms} ms`;
  return `${digits === "round" ? Math.round(ms) : Number(ms.toFixed(digits))} ms`;
}

/**
 * Time between two ISO 8601 times for a row: `340 ms` or `1.2 s` below a minute, then
 * `formatSeconds` (`6 min`, `1 h 5 min`). Null when either is missing, empty or invalid, or `to` is before `from`.
 */
export function formatSpan(
  from: string | null,
  to: string | null,
): string | null {
  const ms = msBetween(from, to);
  if (ms === null || ms < 0) return null;
  return ms < 60_000 ? formatMs(ms) : formatSeconds(ms / 1000);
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
  const days = Math.ceil(ms / DAY_MS);
  return `${days} ${days === 1 ? "day" : "days"} left`;
}

/** `62 %` from a 0..1 ratio, rounded; null in, null out (callers show "not available"). */
export function formatRatio(ratio: number | null): string | null {
  return ratio === null ? null : `${Math.round(ratio * 100)} %`;
}

/** `3.2` for chunks per turn: one decimal. */
export function formatPerTurn(perTurn: number): string {
  return perTurn.toFixed(1);
}

/** Mark of a span status, or null: only a failed call (`error`) is marked; `ok` and `unset` are not. */
export function statusLabel(status: string | null): string | null {
  return status === "error" ? "Failed" : null;
}

/** Span status as shown: the OTel value, with `unset` read as "not set". */
export function spanStatusText(status: string): string {
  return status === "unset" ? "not set" : status;
}

/** Tooltip of the mark of a span status; undefined when it has no mark. */
export function statusHint(status: string | null): string | undefined {
  return status === "error" ? "The call ended with status error." : undefined;
}

/** `0.84` for a 0..1 score. */
export function formatScore(score: number | null): string {
  return score === null ? "n/a" : score.toFixed(2);
}

/** Short form of a content hash for display; `none` when absent. */
export function shortHash(hash: string | null | undefined): string {
  return hash ? hash.slice(0, 8) : "none";
}

/** `8a1f03c9`, or `no hash` when the event sent none. */
export function hashLabel(hash: string | null | undefined): string {
  return hash ? hash.slice(0, 8) : "no hash";
}

/** `42 s`, `6 min`, `2 h 14 min`, `3 d 4 h` from a number of seconds (rounded, two units at most). */
export function formatSeconds(seconds: number): string {
  const s = Math.round(seconds);
  if (s < 60) return `${s} s`;
  const min = Math.floor(s / 60);
  if (min < 60) return `${min} min`;
  const h = Math.floor(min / 60);
  if (h < 24) return min % 60 === 0 ? `${h} h` : `${h} h ${min % 60} min`;
  const d = Math.floor(h / 24);
  return h % 24 === 0 ? `${d} d` : `${d} d ${h % 24} h`;
}

/** `812 B`, `64 KiB`, `1.5 MiB` from a number of bytes (binary units, one decimal at most). */
export function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const units = ["KiB", "MiB", "GiB"] as const;
  let value = bytes / 1024;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  const shown = Number.isInteger(Math.round(value * 10) / 10)
    ? Math.round(value).toString()
    : value.toFixed(1);
  return `${shown} ${units[unit]}`;
}

/** Size of a string in UTF-8 bytes. */
export function utf8Bytes(text: string): number {
  return new TextEncoder().encode(text).length;
}

/** `3 chunks`, `1 chunk` for a free-text noun (a kind): a word that already ends in "s" stays as it is. */
export function countOf(n: number, noun: string): string {
  return plural(n, noun, noun.endsWith("s") ? noun : undefined);
}

/** `1 step`, `2 steps`; pass `many` for an irregular plural. */
export function plural(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`;
}

/** The words of each observer level (the slug is the wire value). */
export const OBSERVER_LEVEL_LABEL: Readonly<
  Record<"versions-only" | "content-hashes", string>
> = {
  "versions-only": "versions only",
  "content-hashes": "content hashes",
};
