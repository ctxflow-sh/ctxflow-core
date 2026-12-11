import {
  DATA_KIND,
  DATA_RECORD_IDS,
  DATA_RECORD_VERSIONS,
  DATA_SOURCE,
} from "../semconv/generated";
import type { Attributes } from "./types";

/**
 * Reader of the C7 keys (`ctxflow.data.*`): the records a tool read, as `record` context items.
 * Pure: attributes in, records out. A record is a source, an id and a version, never its content.
 */

/** An id the app declared: text as is, an integer in decimal; anything else is not an id. */
function idOf(value: unknown): string | undefined {
  if (typeof value === "string") return value.trim() === "" ? undefined : value;
  if (typeof value === "number" && Number.isSafeInteger(value)) {
    return String(value);
  }
  return undefined;
}

/** The declared source of the read, or undefined when it is absent or empty. */
function sourceOf(a: Attributes): string | undefined {
  const source = a.string(DATA_SOURCE);
  return source === undefined || source.trim() === "" ? undefined : source;
}

/** The declared id list, or undefined when `record_ids` is absent or not a list (C7 is ignored). */
function idListOf(a: Attributes): unknown[] | undefined {
  const ids = a.json(DATA_RECORD_IDS);
  return Array.isArray(ids) ? ids : undefined;
}

/**
 * The versions by position of the ids; none when the lists differ in length (P3). A version that
 * is empty or not text or an integer leaves its item without one.
 */
function versionsOf(a: Attributes, count: number): (string | undefined)[] {
  const raw = a.json(DATA_RECORD_VERSIONS);
  if (!Array.isArray(raw) || raw.length !== count) return [];
  return raw.map((v) => idOf(v));
}

/** A record a span declared: its valid id, its position in `record_ids` and its version, if any. */
export interface DeclaredRecord {
  id: string;
  position: number;
  version: string | undefined;
}

/**
 * The records of a span by the C7 rules (D22), for readers and writers alike: one entry per valid
 * id; a repeated id keeps its first position; versions by position only when the lists match in
 * length. Empty when the span has no source or no list of ids.
 */
export function declaredRecords(a: Attributes): {
  source: string;
  kind: string | undefined;
  records: DeclaredRecord[];
} | null {
  const source = sourceOf(a);
  const ids = idListOf(a);
  if (source === undefined || ids === undefined) return null;
  const versions = versionsOf(a, ids.length);
  const kind = a.string(DATA_KIND);
  const seen = new Set<string>();
  const records: DeclaredRecord[] = [];
  ids.forEach((raw, position) => {
    const id = idOf(raw);
    if (id === undefined || seen.has(id)) return;
    seen.add(id);
    records.push({ id, position, version: versions[position] });
  });
  return {
    source,
    kind: kind === undefined || kind === "" ? undefined : kind,
    records,
  };
}
