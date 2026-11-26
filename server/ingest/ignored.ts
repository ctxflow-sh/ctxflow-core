import { z } from "zod";
import {
  IGNORED_ATTRIBUTES_DAYS,
  IGNORED_ATTRIBUTE_REASONS,
  IGNORED_TOP_KEYS,
  noIgnoredAttributes,
  type IgnoredAttributeKey,
  type IgnoredAttributeReason,
  type IgnoredAttributes,
} from "../../shared/capabilities";

/**
 * Count of the attributes the ingest left out (ADR-015): per request, pending in the process, and
 * as stored in `environment.ignored_attributes` (one bucket per UTC day, the last
 * {@link IGNORED_ATTRIBUTES_DAYS} days). Pure functions, no state.
 */

/** Distinct keys a tally keeps per reason; past it, only the count grows. */
const MAX_TALLY_KEYS = 32;
/** Keys a stored day keeps per reason (the most frequent). */
const MAX_STORED_KEYS = 20;
/** Characters of a key that are kept: keys are attacker-chosen. */
const MAX_SHOWN_KEY = 120;
const DAY_MS = 86_400_000;

/** Attributes left out, per reason, with the count of each key (bounded). */
export interface IgnoredTally {
  counts: Record<IgnoredAttributeReason, number>;
  keys: Record<IgnoredAttributeReason, Map<string, number>>;
}

/** A tally with nothing counted. */
export function emptyTally(): IgnoredTally {
  return {
    counts: { unknown_key: 0, over_limit: 0 },
    keys: { unknown_key: new Map(), over_limit: new Map() },
  };
}

/** Attributes counted in `tally`, all reasons. */
export function tallyTotal(tally: IgnoredTally): number {
  return tally.counts.unknown_key + tally.counts.over_limit;
}

/** An unknown key is named only when it looks like a registry key. */
const UNKNOWN_KEY_SHAPE = /^ctxflow\.[a-z0-9_.]+$/;
const UNKNOWN_KEY_PLACEHOLDER = "ctxflow.<unprintable or invalid>";

/**
 * The key as it is counted. An unknown key: itself when it has the shape of a registry key and
 * at most {@link MAX_SHOWN_KEY} characters, else a placeholder (a key name can carry data). Any
 * other key: printable ASCII cut to {@link MAX_SHOWN_KEY}, else a placeholder.
 */
function shownKey(reason: IgnoredAttributeReason, key: string): string {
  if (reason === "unknown_key")
    return UNKNOWN_KEY_SHAPE.test(key) && key.length <= MAX_SHOWN_KEY
      ? key
      : UNKNOWN_KEY_PLACEHOLDER;
  if (!/^[\x20-\x7e]*$/.test(key)) return "(non-printable key)";
  return key.length > MAX_SHOWN_KEY ? `${key.slice(0, MAX_SHOWN_KEY)}...` : key;
}

/** Counts `count` attributes with `key` left out for `reason`. */
export function addIgnored(
  tally: IgnoredTally,
  reason: IgnoredAttributeReason,
  key: string,
  count = 1,
): void {
  tally.counts[reason] += count;
  const keys = tally.keys[reason];
  const shown = shownKey(reason, key);
  const known = keys.get(shown);
  if (known !== undefined) keys.set(shown, known + count);
  else if (keys.size < MAX_TALLY_KEYS) keys.set(shown, count);
}

/** Adds `from` to `into`. */
export function mergeTally(into: IgnoredTally, from: IgnoredTally): void {
  for (const reason of IGNORED_ATTRIBUTE_REASONS) {
    const listed = [...from.keys[reason].values()].reduce((a, b) => a + b, 0);
    for (const [key, count] of from.keys[reason])
      addIgnored(into, reason, key, count);
    // Counts of keys the source could not list are kept in the total.
    into.counts[reason] += from.counts[reason] - listed;
  }
}

const reasonDay = z.object({
  count: z.number().int().min(0),
  keys: z.record(z.string(), z.number().int().min(0)),
});
type ReasonDay = z.output<typeof reasonDay>;
const storedSchema = z.object({
  writtenAt: z.iso.datetime(),
  days: z.record(
    z.string().regex(/^\d{4}-\d{2}-\d{2}$/),
    z.partialRecord(z.enum(IGNORED_ATTRIBUTE_REASONS), reasonDay),
  ),
});
/** Stored shape of `environment.ignored_attributes`. */
export type StoredIgnored = z.output<typeof storedSchema>;

/** The stored value, or null when it is empty or malformed (it is then started again). */
function parseStored(stored: unknown): StoredIgnored | null {
  const parsed = storedSchema.safeParse(stored);
  return parsed.success ? parsed.data : null;
}

function dayOf(ms: number): string {
  return new Date(ms).toISOString().slice(0, 10);
}

/** The first day (UTC, `YYYY-MM-DD`) of the period that ends on the day of `now`. */
function firstDay(now: number): string {
  return dayOf(now - (IGNORED_ATTRIBUTES_DAYS - 1) * DAY_MS);
}

function topEntries(
  keys: Record<string, number>,
  limit: number,
): [string, number][] {
  return Object.entries(keys)
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .slice(0, limit);
}

/**
 * The stored value with `tally` added to the day of `now`: days before the period are dropped and
 * each day keeps its {@link MAX_STORED_KEYS} most frequent keys per reason.
 */
export function mergeStored(
  stored: unknown,
  tally: IgnoredTally,
  now: number,
): StoredIgnored {
  const since = firstDay(now);
  const days = Object.fromEntries(
    Object.entries(parseStored(stored)?.days ?? {}).filter(
      ([day]) => day >= since,
    ),
  );
  const today = dayOf(now);
  const bucket = days[today] ?? {};
  for (const reason of IGNORED_ATTRIBUTE_REASONS) {
    if (tally.counts[reason] === 0) continue;
    const day: ReasonDay = bucket[reason] ?? { count: 0, keys: {} };
    const keys = { ...day.keys };
    for (const [key, count] of tally.keys[reason])
      keys[key] = (keys[key] ?? 0) + count;
    bucket[reason] = {
      count: day.count + tally.counts[reason],
      keys: Object.fromEntries(topEntries(keys, MAX_STORED_KEYS)),
    };
  }
  days[today] = bucket;
  return { writtenAt: new Date(now).toISOString(), days };
}

/** Adds the count and the keys of one stored day of `reason` to the summary being built. */
function addDay(
  out: IgnoredAttributes,
  keys: Map<string, IgnoredAttributeKey>,
  reason: IgnoredAttributeReason,
  day: ReasonDay,
): void {
  out.byReason[reason] += day.count;
  for (const [key, count] of Object.entries(day.keys)) {
    const id = `${reason}\u0000${key}`;
    const seen = keys.get(id);
    if (seen === undefined) keys.set(id, { key, reason, count });
    else seen.count += count;
  }
}

/** What the stored value says about the period that ends at `now`; malformed gives none. */
export function summarizeIgnored(
  stored: unknown,
  now: number,
): IgnoredAttributes {
  const parsed = parseStored(stored);
  const out = noIgnoredAttributes();
  if (parsed === null) return out;
  const since = firstDay(now);
  const keys = new Map<string, IgnoredAttributeKey>();
  for (const [day, bucket] of Object.entries(parsed.days)) {
    if (day < since) continue;
    for (const reason of IGNORED_ATTRIBUTE_REASONS) {
      const r = bucket[reason];
      if (r !== undefined) addDay(out, keys, reason, r);
    }
  }
  out.total = out.byReason.unknown_key + out.byReason.over_limit;
  out.topKeys = [...keys.values()]
    .sort((a, b) => b.count - a.count || a.key.localeCompare(b.key))
    .slice(0, IGNORED_TOP_KEYS);
  out.lastSeen =
    out.total > 0 ? new Date(Date.parse(parsed.writtenAt)).toISOString() : null;
  return out;
}
