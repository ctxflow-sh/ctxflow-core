import {
  FILTER_ALLOWED_KEY_PATTERNS,
  FILTER_ALLOWED_KEYS,
  contentKind,
  type ContentKind,
} from "../semconv";
import type { AnyValue, KeyValue } from "./otlp-schema";
import type { JsonValue } from "../ledger";

/**
 * Custody guard (ADR-006, defence in depth): the collector replaces content upstream; the core
 * rejects whatever still looks like content. Pure functions, no state.
 */

/** Why a request is refused (HTTP 400). Messages name keys, never values. */
export class Rejection extends Error {}

/** The request is over a size limit (HTTP 413). */
export class TooLarge extends Rejection {}

/** Deepest nesting of `AnyValue` (array and key-value list levels) that is accepted. */
export const MAX_VALUE_DEPTH = 32;
/** Most attribute entries (all levels, all lists) in one request. */
export const MAX_ATTRIBUTES = 200_000;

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

/**
 * Content kind of an attribute, tested on its full dotted path (`parent.child`, `parent.<i>` for
 * array items) and on its bare key, each also lowercased. `drop` wins over `filter`.
 */
function kindOf(path: string, key: string): ContentKind | null {
  let kind: ContentKind | null = null;
  for (const candidate of [path, key, path.toLowerCase(), key.toLowerCase()]) {
    const k = contentKind(candidate);
    if (k === "drop") return "drop";
    if (k === "filter") kind = "filter";
  }
  return kind;
}

/**
 * A `filter` key may only carry a JSON object whose keys are on the allow-list and whose values
 * are scalars (string, number or boolean). Values are checked by type only.
 */
function checkFilterValue(path: string, value: AnyValue | undefined): void {
  const text = value?.stringValue;
  let parsed: unknown;
  try {
    parsed = text === undefined ? undefined : JSON.parse(text);
  } catch {
    parsed = undefined;
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    throw new Rejection(
      `attribute ${show(path)} must be a JSON object of allowed keys`,
    );
  }
  for (const [member, memberValue] of Object.entries(parsed)) {
    if (!filterKeyAllowed(member)) {
      throw new Rejection(
        `attribute ${show(path)} holds a key that is not allowed: ${show(member)}`,
      );
    }
    const t = typeof memberValue;
    if (t !== "string" && t !== "number" && t !== "boolean") {
      throw new Rejection(
        `attribute ${show(path)} holds a non-scalar value at ${show(member)}`,
      );
    }
  }
}

/** Running count of attribute entries in a request. */
export interface AttributeCounter {
  count: number;
}

function visit(
  key: string,
  value: AnyValue | undefined,
  parent: string | null,
  depth: number,
  counter: AttributeCounter,
): void {
  if (depth > MAX_VALUE_DEPTH)
    throw new Rejection("attribute value is nested too deeply");
  counter.count += 1;
  if (counter.count > MAX_ATTRIBUTES) throw new TooLarge("too many attributes");
  const path = parent === null ? key : `${parent}.${key}`;
  const kind = kindOf(path, key);
  if (kind === "drop") {
    throw new Rejection(
      `attribute ${show(path)} carries content and is not accepted`,
    );
  }
  if (kind === "filter") {
    checkFilterValue(path, value);
    return;
  }
  for (const child of value?.kvlistValue?.values ?? []) {
    visit(child.key, child.value, path, depth + 1, counter);
  }
  (value?.arrayValue?.values ?? []).forEach((item, i) => {
    visit(String(i), item, path, depth + 1, counter);
  });
}

/**
 * Rejects content at any depth of an attribute list: the dotted path of every nested key-value
 * list entry and array item (`parent.child`, `parent.<i>`) and its bare key are tested, so
 * `input` holding `{value: ...}` is `input.value`.
 */
export function assertNoContent(
  list: readonly KeyValue[],
  counter: AttributeCounter,
): void {
  for (const { key, value } of list) visit(key, value, null, 1, counter);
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
export function anyValueToPayload(
  value: AnyValue | undefined,
  depth = 1,
): JsonValue {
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
