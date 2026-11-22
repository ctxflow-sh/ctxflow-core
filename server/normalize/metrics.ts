/**
 * Structured logs and in-process counters of the normalizer. Logs are one JSON object per line
 * with names, ids and counts only, never span payloads or error messages (Drizzle messages hold
 * the SQL parameters). Counters are per process; the sweep task returns a snapshot.
 */
const counters = new Map<string, number>();

/** Adds to a counter, e.g. `adapter_failures.ctxflow@1`. */
export function count(name: string, by = 1): void {
  counters.set(name, (counters.get(name) ?? 0) + by);
}

export function counterSnapshot(): Record<string, number> {
  return Object.fromEntries(counters);
}

/** One JSON line on stderr. */
export function logEvent(
  event: string,
  fields: Record<string, string | number | null>,
): void {
  console.error(
    JSON.stringify({
      level: "error",
      ts: new Date().toISOString(),
      event,
      ...fields,
    }),
  );
}
