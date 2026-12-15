import {
  FILTER_ALLOWED_KEY_PATTERNS,
  FILTER_ALLOWED_KEYS,
  contentKindFrom,
  isGatedKey,
  type ContentKind,
} from "../semconv";
import { ATTRIBUTE_LIMITS } from "#shared/capabilities";
import type { AnyValue, KeyValue } from "./otlp-schema";
import type { JsonValue } from "../ledger";

/**
 * Structural checks of OTLP attributes (keys, nesting, counts, storable values) and the content
 * split: content attributes are taken off the span (`splitContent`) to be stored apart
 * or dropped; in a resource or scope the core rejects them (`assertNoContent`). Pure functions, no state.
 */

/** Why a request is refused (HTTP 400). Messages name keys, never values. */
export class Rejection extends Error {}

/** The request is over a size limit (HTTP 413). */
export class TooLarge extends Rejection {}

/** Deepest nesting of `AnyValue` (array and key-value list levels) that is accepted. */
const MAX_VALUE_DEPTH = 32;
/** Most spans in one request. */
export const MAX_SPANS = 20_000;
/** Most span events, and most span links, in one request. */
const MAX_EVENTS = 200_000;
const MAX_LINKS = 200_000;
/** Most attribute entries (all levels, all lists) in one request. */
export const MAX_ATTRIBUTES = 200_000;
/** Longest attribute key the walk looks into (the same limit `limits.ts` applies to keys). */
const MAX_KEY_LENGTH = ATTRIBUTE_LIMITS.keyChars;
/**
 * Most `resourceSpans` plus `scopeSpans` (and resource and scope headers) in one request. An empty
 * container is the cheapest element an attacker can send (2 bytes) and no real batch needs more:
 * exporters send one resource and a few scopes.
 */
export const MAX_RESOURCE_SCOPES = 1_000;
/**
 * Most messages and containers (protobuf messages, JSON objects and arrays) of one request,
 * counted before decoding (`prescan.ts`). The one number to tune for the memory of the runtime.
 * It does NOT protect a small isolate (128 MB) on its own: at this size a flood of the cheapest
 * element still decodes to hundreds of MB. What does: the per-kind caps of the pre-scan (spans,
 * events, links, attributes, resources and scopes, each bounded by its own limit) and the schema
 * parse that stops at the first invalid element. This total is the most that a request inside
 * those caps can hold: 3 per attribute entry (key-value, value, list), one per event and per
 * link, 5 per span (span, status, three lists), plus 50,000 for the resource, scope and wrapper
 * levels. About 1.15 million, far above any real batch.
 */
const MAX_RAW_ELEMENTS =
  3 * MAX_ATTRIBUTES + MAX_EVENTS + MAX_LINKS + 5 * MAX_SPANS + 50_000;

/** Default maximum body size of an ingest request, also after decompression. */
const DEFAULT_MAX_BODY_BYTES = 5 * 1024 * 1024;

/** Size limits of an ingest request that an operator may lower. */
interface IngestLimits {
  /** Most bytes of a request body, also after decompression. */
  maxBodyBytes: number;
  /** Most span events in one request. */
  maxEvents: number;
  /** Most span links in one request. */
  maxLinks: number;
  /** Most raw elements (messages and containers) in one request. */
  maxElements: number;
}

/** A positive integer from `raw`, `fallback` when unset or empty; throws on anything else or above `max`. */
function parseLimit(
  env: Record<string, string | undefined>,
  name: string,
  fallback: number,
  max: number,
): number {
  const text = env[name]?.trim() ?? "";
  if (text === "") return fallback;
  const value = Number(text);
  if (!Number.isInteger(value) || value < 1 || value > max) {
    throw new Error(
      `${name} must be a whole number from 1 to ${max}, or empty for the default of ${fallback} (got "${text}")`,
    );
  }
  return value;
}

/**
 * The ingest size limits from `CTXFLOW_INGEST_MAX_BODY_BYTES`, `CTXFLOW_INGEST_MAX_EVENTS`,
 * `CTXFLOW_INGEST_MAX_LINKS` and `CTXFLOW_INGEST_MAX_ELEMENTS`. Unset or empty keeps the default.
 * Events, links and elements may only be lowered; the body size may be set to any positive
 * integer. Throws on any other value: a limit that is mistyped must not silently become another.
 */
export function parseIngestLimits(
  env: Record<string, string | undefined>,
): IngestLimits {
  return {
    maxBodyBytes: parseLimit(
      env,
      "CTXFLOW_INGEST_MAX_BODY_BYTES",
      DEFAULT_MAX_BODY_BYTES,
      Number.MAX_SAFE_INTEGER,
    ),
    maxEvents: parseLimit(
      env,
      "CTXFLOW_INGEST_MAX_EVENTS",
      MAX_EVENTS,
      MAX_EVENTS,
    ),
    maxLinks: parseLimit(env, "CTXFLOW_INGEST_MAX_LINKS", MAX_LINKS, MAX_LINKS),
    maxElements: parseLimit(
      env,
      "CTXFLOW_INGEST_MAX_ELEMENTS",
      MAX_RAW_ELEMENTS,
      MAX_RAW_ELEMENTS,
    ),
  };
}

let ingestLimits: IngestLimits | undefined;

/** The effective ingest limits, read from the environment once per process (or Worker isolate). */
export function getIngestLimits(): IngestLimits {
  ingestLimits ??= parseIngestLimits(process.env);
  return ingestLimits;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null;
}

function items(value: unknown): readonly unknown[] {
  return Array.isArray(value) ? value : [];
}

/** The object entries of a decoded JSON list; anything else in it is skipped. */
function records(value: unknown): Record<string, unknown>[] {
  return items(value).filter(isRecord);
}

/**
 * Counts spans, events and links of an untrusted decoded request (JSON-mapping field names)
 * before any schema validation, so an amplified body fails fast with {@link TooLarge}.
 */
export function assertRawCounts(raw: unknown): void {
  const tally = { spans: 0, events: 0, links: 0 };
  if (!isRecord(raw)) return;
  const limits = getIngestLimits();
  for (const rs of records(raw.resourceSpans)) {
    for (const ss of records(rs.scopeSpans)) countScope(ss, tally, limits);
  }
}

/** Adds the spans, events and links of one `scopeSpans` entry to `tally`, throwing over a cap. */
function countScope(
  ss: Record<string, unknown>,
  tally: { spans: number; events: number; links: number },
  limits: IngestLimits,
): void {
  const list = items(ss.spans);
  tally.spans += list.length;
  if (tally.spans > MAX_SPANS) throw new TooLarge("too many spans");
  for (const span of records(list)) {
    tally.events += items(span.events).length;
    tally.links += items(span.links).length;
  }
  if (tally.events > limits.maxEvents)
    throw new TooLarge("too many span events");
  if (tally.links > limits.maxLinks) throw new TooLarge("too many span links");
}

const ALLOWED_PATTERNS = FILTER_ALLOWED_KEY_PATTERNS.map((p) => new RegExp(p));
const BASE64 =
  /^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$/;
const INT64_MIN = -(BigInt(2) ** BigInt(63));
const INT64_MAX = BigInt(2) ** BigInt(63) - BigInt(1);

/** Keys are attacker-chosen: cap what an error message repeats. */
function show(key: string): string {
  return key.length > 120 ? `${key.slice(0, 120)}...` : key;
}

function filterKeyAllowed(key: string): boolean {
  return (
    FILTER_ALLOWED_KEYS.includes(key) ||
    ALLOWED_PATTERNS.some((p) => p.test(key))
  );
}

/** NFKC-normalized, lowercased key, the form the content patterns are tested on. */
function normalizeKey(key: string): string {
  return key.normalize("NFKC").toLowerCase();
}

/**
 * Content kind of an attribute: every suffix of its key path (`a.b.c`, `b.c`, `c`; array items
 * count as `<i>`) is tested, so a wrapper key cannot hide `input.value`. `norm` holds the keys
 * already normalized with {@link normalizeKey} (done once per key, not once per descendant).
 * `drop` wins over `filter`. O(depth^2) with depth <= MAX_VALUE_DEPTH and keys <= MAX_KEY_LENGTH.
 */
function kindOf(norm: readonly string[]): ContentKind | null {
  let kind: ContentKind | null = null;
  for (let i = 0; i < norm.length; i++) {
    const k = contentKindFrom(norm, i);
    if (k === "drop") return "drop";
    if (k === "filter") kind = "filter";
  }
  return kind;
}

/** Keys must be plain ASCII (no format characters, no look-alike letters from other scripts). */
function assertPlainKey(key: string): void {
  if (/\p{Cf}/u.test(key) || /\P{ASCII}/u.test(key)) {
    throw new Rejection(
      `attribute key ${show(JSON.stringify(key))} must be plain ASCII without format characters`,
    );
  }
}

/**
 * A `filter` key may only carry a JSON object whose keys are on the allow-list and whose values
 * are scalars (string, number or boolean). Values are checked by type only. Returns why the
 * value is refused, or null when it is accepted.
 */
function filterProblem(
  path: string,
  value: AnyValue | undefined,
): string | null {
  const parsed = parseObject(value);
  if (parsed === null) {
    return `attribute ${show(path)} must be a JSON object of allowed keys`;
  }
  for (const [member, memberValue] of Object.entries(parsed)) {
    if (!filterKeyAllowed(member)) {
      return `attribute ${show(path)} holds a key that is not allowed: ${show(member)}`;
    }
    if (!isScalar(memberValue)) {
      return `attribute ${show(path)} holds a non-scalar value at ${show(member)}`;
    }
  }
  return null;
}

/** The JSON object a string value holds, or null. */
function parseObject(
  value: AnyValue | undefined,
): Record<string, unknown> | null {
  const text = value?.stringValue;
  let parsed: unknown;
  try {
    parsed = text === undefined ? undefined : JSON.parse(text);
  } catch {
    parsed = undefined;
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    return null;
  }
  return Object.fromEntries(Object.entries(parsed));
}

function isScalar(value: unknown): boolean {
  const t = typeof value;
  return t === "string" || t === "number" || t === "boolean";
}

/**
 * The allowed part of a `filter` value: its allow-listed members with scalar values, as JSON
 * text; null when nothing is left (or the value is not a JSON object).
 */
function filteredValue(value: AnyValue | undefined): string | null {
  const parsed = parseObject(value);
  if (parsed === null) return null;
  const kept = Object.entries(parsed).filter(
    ([member, memberValue]) =>
      filterKeyAllowed(member) && isScalar(memberValue),
  );
  return kept.length === 0 ? null : JSON.stringify(Object.fromEntries(kept));
}

/**
 * `value` without the `gated` members of the `filter` values it holds, walking the same paths as
 * `visit` (every nested key-value entry and array item, the key path tested with `kindOf`).
 * Returns the same object when nothing changed, and undefined when a `filter` value is left empty.
 *
 * Invariants that keep this walk safe and separate from `visit` (which throws and counts):
 * - A depth check runs on the list before this does (`attributesToPayload` in `trimmed`, ahead of
 *   `visit` or `assertNoContent`), so depth is bounded by `MAX_VALUE_DEPTH` and the recursion
 *   here cannot run away.
 * - `oneMember` (in `attributesToPayload`, the first step of `trimmed`) already rejected a value
 *   that sets both `kvlistValue` and `arrayValue`, so the two branches below never apply to the
 *   same value.
 */
function gatedOut(
  key: string,
  value: AnyValue | undefined,
  parents: readonly string[],
): AnyValue | undefined {
  const keys = [...parents, key];
  if (kindOf(keys) === "filter") {
    const members = parseObject(value);
    if (members === null || !Object.keys(members).some(isGatedKey))
      return value;
    const rest = Object.entries(members).filter(([m]) => !isGatedKey(m));
    return rest.length === 0
      ? undefined
      : { stringValue: JSON.stringify(Object.fromEntries(rest)) };
  }
  if (value?.kvlistValue !== undefined) {
    const entries = value.kvlistValue.values ?? [];
    const rewritten = entries.flatMap((child) => {
      const next = gatedOut(child.key, child.value, keys);
      return next === undefined ? [] : [{ key: child.key, value: next }];
    });
    const changed =
      rewritten.length !== entries.length ||
      rewritten.some((e, i) => e.value !== entries[i]?.value);
    return changed ? { ...value, kvlistValue: { values: rewritten } } : value;
  }
  if (value?.arrayValue !== undefined) {
    const items = value.arrayValue.values ?? [];
    const rewritten = items.map(
      (item, i) => gatedOut(String(i), item, keys) ?? {},
    );
    const changed = rewritten.some((item, i) => item !== items[i]);
    return changed ? { ...value, arrayValue: { values: rewritten } } : value;
  }
  return value;
}

/**
 * The list without the `gated` keys (semconv): top-level attributes marked `gated`, and the
 * `gated` members of any `filter` value at any depth (the metadata of a retrieved document).
 * Used when the project does not store text, so the value never reaches the ledger.
 */
export function withoutGated(list: readonly KeyValue[]): KeyValue[] {
  return list.flatMap((attribute) => {
    if (isGatedKey(attribute.key)) return [];
    const value = gatedOut(attribute.key, attribute.value, []);
    return value === undefined ? [] : [{ key: attribute.key, value }];
  });
}

/** Running count of attribute entries in a request. */
export interface AttributeCounter {
  count: number;
}

/** Rejects duplicate and non-ASCII keys of one key-value list. */
function checkList(list: readonly KeyValue[], nested: boolean): void {
  const seen = new Set<string>();
  for (const { key } of list) {
    assertPlainKey(key);
    if (seen.has(key)) {
      throw new Rejection(`attribute key ${show(key)} is repeated`);
    }
    seen.add(key);
    if (nested && key.toLowerCase().startsWith("ctxflow.")) {
      throw new Rejection(
        `attribute key ${show(key)} is reserved and only valid at the top level`,
      );
    }
  }
}

/** What the walk does with content: throw (no text stored) or note it (text stored apart). */
type OnContent = (message: string) => void;

const reject: OnContent = (message) => {
  throw new Rejection(message);
};

/**
 * Walks one attribute. `parents` are the keys above it as received and `normParents` the same
 * keys normalized. A key over {@link MAX_KEY_LENGTH} is not looked into (nor its value): its
 * normalization and path joins would cost the length of the key for each descendant. Left
 * unwalked, the whole top-level attribute is still left out as `over_limit` by `trimValues`
 * (`fits` refuses any key over the limit), so it is never stored and keeps no content.
 */
function visit(
  key: string,
  value: AnyValue | undefined,
  parents: readonly string[],
  normParents: readonly string[],
  depth: number,
  counter: AttributeCounter,
  onContent: OnContent,
): void {
  if (depth > MAX_VALUE_DEPTH)
    throw new Rejection("attribute value is nested too deeply");
  counter.count += 1;
  if (counter.count > MAX_ATTRIBUTES) throw new TooLarge("too many attributes");
  if (key.length > MAX_KEY_LENGTH) return;
  const keys = [...parents, key];
  const norm = [...normParents, normalizeKey(key)];
  const kind = kindOf(norm);
  if (kind === "drop") {
    onContent(
      `attribute ${show(keys.join("."))} carries content and is not accepted`,
    );
    // Stored apart: its structure is still checked like any other value.
  } else if (kind === "filter") {
    const problem = filterProblem(keys.join("."), value);
    if (problem !== null) onContent(problem);
    return;
  }
  if (value?.kvlistValue !== undefined)
    checkList(value.kvlistValue.values ?? [], true);
  for (const child of value?.kvlistValue?.values ?? []) {
    visit(child.key, child.value, keys, norm, depth + 1, counter, onContent);
  }
  (value?.arrayValue?.values ?? []).forEach((item, i) => {
    visit(String(i), item, keys, norm, depth + 1, counter, onContent);
  });
}

/**
 * Rejects content at any depth: every suffix of each nested key path is tested (`wrapper.input.value`
 * as `input.value`), and duplicate, non-ASCII or nested `ctxflow.*` keys.
 */
export function assertNoContent(
  list: readonly KeyValue[],
  counter: AttributeCounter,
): void {
  checkList(list, false);
  for (const { key, value } of list)
    visit(key, value, [], [], 1, counter, reject);
}

/** An attribute list split in what the ledger keeps and the content that is stored apart. */
export interface ContentSplit {
  kept: KeyValue[];
  /** Top-level attributes that carry content, as received. */
  content: KeyValue[];
}

/**
 * Splits content off an attribute list (the project stores text). The same walk as
 * {@link assertNoContent}: a top-level attribute with content at any depth (or a `filter` value
 * that is not allowed) goes to `content` whole. A top-level `filter` key keeps its allowed
 * members in the ledger. Every other check (duplicates, keys, depth, counts) still rejects.
 */
export function splitContent(
  list: readonly KeyValue[],
  counter: AttributeCounter,
): ContentSplit {
  checkList(list, false);
  const kept: KeyValue[] = [];
  const content: KeyValue[] = [];
  for (const attribute of list) {
    let found = false;
    visit(attribute.key, attribute.value, [], [], 1, counter, () => {
      found = true;
    });
    if (!found) {
      kept.push(attribute);
      continue;
    }
    content.push(attribute);
    if (kindOf([normalizeKey(attribute.key)]) === "filter") {
      const allowed = filteredValue(attribute.value);
      if (allowed !== null) {
        kept.push({ key: attribute.key, value: { stringValue: allowed } });
      }
    }
  }
  return { kept, content };
}

function oneMember(value: AnyValue): void {
  const set = [
    value.stringValue,
    value.boolValue,
    value.intValue,
    value.doubleValue,
    value.arrayValue,
    value.kvlistValue,
    value.bytesValue,
  ].filter((m) => m !== undefined).length;
  if (set > 1) throw new Rejection("attribute value has more than one member");
}

function int64(value: string | number): string {
  const n = BigInt(value);
  if (n < INT64_MIN || n > INT64_MAX)
    throw new Rejection("int64 value out of range");
  return n.toString();
}

/** Canonical base64 of a `bytesValue` (JSON gives base64 text, protobuf gives bytes). */
function base64(value: string | Uint8Array): string {
  if (typeof value !== "string") return Buffer.from(value).toString("base64");
  if (!BASE64.test(value))
    throw new Rejection("bytesValue is not valid base64");
  return value;
}

/**
 * `AnyValue` as a plain JSON value, for schema validation. int64 beyond 2^53 stays a decimal
 * string (so it fails an `integer` schema type instead of losing precision).
 */
export function anyValueToJson(
  value: AnyValue | undefined,
  depth = 1,
): JsonValue {
  if (depth > MAX_VALUE_DEPTH)
    throw new Rejection("attribute value is nested too deeply");
  if (value === undefined) return null;
  if (value.stringValue !== undefined) return value.stringValue;
  if (value.boolValue !== undefined) return value.boolValue;
  if (value.intValue !== undefined) {
    const n = Number(value.intValue);
    return Number.isSafeInteger(n) ? n : int64(value.intValue);
  }
  if (value.doubleValue !== undefined) return value.doubleValue;
  if (value.arrayValue !== undefined) {
    return (value.arrayValue.values ?? []).map((v) =>
      anyValueToJson(v, depth + 1),
    );
  }
  if (value.kvlistValue !== undefined) {
    return attributesToJson(value.kvlistValue.values ?? [], depth + 1);
  }
  if (value.bytesValue !== undefined) return base64(value.bytesValue);
  return null;
}

/** Attribute list as a plain object (the last duplicate key wins), for schema validation. */
export function attributesToJson(
  list: readonly KeyValue[],
  depth = 1,
): Record<string, JsonValue> {
  const out: Record<string, JsonValue> = {};
  for (const { key, value } of list) out[key] = anyValueToJson(value, depth);
  return out;
}

/**
 * `AnyValue` in OTLP JSON form for the ledger payload, so the original type survives (string,
 * bool, int as a decimal string, double, base64 bytes, array, key-value list) and the span can
 * be exported again faithfully. Exactly one member is set; an empty value is `{}`.
 */
function anyValueToPayload(value: AnyValue | undefined, depth = 1): JsonValue {
  if (depth > MAX_VALUE_DEPTH)
    throw new Rejection("attribute value is nested too deeply");
  if (value === undefined) return {};
  oneMember(value);
  if (value.stringValue !== undefined)
    return { stringValue: value.stringValue };
  if (value.boolValue !== undefined) return { boolValue: value.boolValue };
  if (value.intValue !== undefined) return { intValue: int64(value.intValue) };
  if (value.doubleValue !== undefined)
    return { doubleValue: value.doubleValue };
  if (value.arrayValue !== undefined) {
    return {
      arrayValue: {
        values: (value.arrayValue.values ?? []).map((v) =>
          anyValueToPayload(v, depth + 1),
        ),
      },
    };
  }
  if (value.kvlistValue !== undefined) {
    return {
      kvlistValue: {
        values: attributesToPayload(value.kvlistValue.values ?? [], depth + 1),
      },
    };
  }
  if (value.bytesValue !== undefined)
    return { bytesValue: base64(value.bytesValue) };
  return {};
}

/** Attribute list for the ledger payload: order and duplicates kept, values typed. */
export function attributesToPayload(
  list: readonly KeyValue[],
  depth = 1,
): JsonValue[] {
  return list.map(({ key, value }) => ({
    key,
    value: anyValueToPayload(value, depth),
  }));
}

/**
 * Strings that `jsonb` cannot hold (U+0000) or that are not well-formed UTF-16 (lone
 * surrogates, which UTF-8 cannot encode) are refused at the boundary, in keys and values.
 */
export function assertStorable(value: JsonValue): void {
  if (typeof value === "string") {
    assertString(value);
  } else if (Array.isArray(value)) {
    value.forEach(assertStorable);
  } else if (typeof value === "object" && value !== null) {
    for (const [key, member] of Object.entries(value)) {
      assertString(key);
      assertStorable(member);
    }
  }
}

function assertString(text: string): void {
  if (text.includes("\u0000") || !text.isWellFormed()) {
    throw new Rejection(
      "strings must be well-formed UTF-8 text without U+0000",
    );
  }
}
