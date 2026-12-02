import { log, type LogLevel } from "../log";

/**
 * Logs and in-process counters of the normalizer. Logs carry names, ids and counts only, never
 * span payloads or error messages (Drizzle messages hold the SQL parameters). Counters are per
 * process; the sweep task returns a snapshot.
 */
const counters = new Map<string, number>();

/** Adds to a counter, e.g. `adapter_failures.ctxflow@1`. */
export function count(name: string, by = 1): void {
  counters.set(name, (counters.get(name) ?? 0) + by);
}

/** Copy of the in-process counters. */
export function counterSnapshot(): Record<string, number> {
  return Object.fromEntries(counters);
}

/** One structured line at `level` (see `server/log.ts`); `error` adds its name, code and stack frames. */
export function logEvent(
  level: Exclude<LogLevel, "debug">,
  event: string,
  fields: Record<string, string | number | null>,
  error?: unknown,
): void {
  log[level](event, fields, error);
}
