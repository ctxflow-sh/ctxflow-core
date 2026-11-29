/** Display helpers for the data views. All times render in UTC so server and client agree. */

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

/** `1.2 s` or `340 ms` between two ISO 8601 times; null when either is missing. */
export function formatDuration(
  from: string | null,
  to: string | null,
): string | null {
  if (from === null || to === null) return null;
  const ms = new Date(to).getTime() - new Date(from).getTime();
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)} s` : `${ms} ms`;
}

/** `62 %` from a 0..1 ratio, rounded; null in, null out (callers show "not available"). */
export function formatRatio(ratio: number | null): string | null {
  return ratio === null ? null : `${Math.round(ratio * 100)} %`;
}

/** `3.2` for chunks per turn: one decimal. */
export function formatPerTurn(perTurn: number): string {
  return perTurn.toFixed(1);
}

/** Span status as shown to people: in OpenTelemetry `unset` means the span reported no error. */
export function statusLabel(status: string | null): string {
  if (status === null) return "unknown";
  return status === "unset" ? "no status (ok)" : status;
}

/** Tooltip that explains a span status. */
export function statusHint(status: string | null): string | undefined {
  if (status === "unset") {
    return "OpenTelemetry status unset: the code did not mark the call as failed or as ok. It is not an error.";
  }
  if (status === "error") return "The call ended with status error.";
  if (status === "ok") return "The call was explicitly marked ok.";
  return undefined;
}

/** `0.84` for a 0..1 score. */
export function formatScore(score: number | null): string {
  return score === null ? "n/a" : score.toFixed(2);
}

/** Time of day in UTC with the fraction of a second when present: `09:46:41.2`. */
export function formatClock(iso: string): string {
  const d = new Date(iso);
  const p = (n: number): string => String(n).padStart(2, "0");
  const base = `${p(d.getUTCHours())}:${p(d.getUTCMinutes())}:${p(d.getUTCSeconds())}`;
  const ms = d.getUTCMilliseconds();
  return ms === 0 ? base : base + (ms / 1000).toString().slice(1);
}

/** Short form of a content hash for display; `none` when absent. */
export function shortHash(hash: string | null | undefined): string {
  return hash ? hash.slice(0, 8) : "none";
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
