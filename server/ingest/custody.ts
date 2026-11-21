import {
  FILTER_ALLOWED_KEY_PATTERNS,
  FILTER_ALLOWED_KEYS,
  contentKind,
} from "../semconv";
import type { AnyValue, KeyValue } from "./otlp-schema";
import type { JsonValue } from "../ledger";

/**
 * Custody guard (ADR-006, defence in depth): the collector replaces content upstream; the core
 * rejects whatever still looks like content. Pure functions, no state.
 */

/** Why a request is refused. Messages name keys, never values. */
export class Rejection extends Error {}

const ALLOWED_PATTERNS = FILTER_ALLOWED_KEY_PATTERNS.map((p) => new RegExp(p));
const HMAC_KEY = /^ctxflow\.custody\.hmac\..+$/;
const LEN_KEY = /^ctxflow\.custody\.len\..+$/;
const HMAC_VALUE = /^[0-9a-f]{64}$/;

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
 * A `filter` key may only carry a JSON object whose keys are on the allow-list and whose values
 * are scalars (string, number or boolean). Values are checked by type only.
 */
function checkFilterValue(key: string, value: AnyValue | undefined): void {
  const text = value?.stringValue;
  let parsed: unknown;
  try {
    parsed = text === undefined ? undefined : JSON.parse(text);
  } catch {
    parsed = undefined;
  }
  if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
    throw new Rejection(
      `attribute ${show(key)} must be a JSON object of allowed keys`,
    );
  }
  for (const [member, memberValue] of Object.entries(parsed)) {
    if (!filterKeyAllowed(member)) {
      throw new Rejection(
        `attribute ${show(key)} holds a key that is not allowed: ${show(member)}`,
      );
    }
    const t = typeof memberValue;
    if (t !== "string" && t !== "number" && t !== "boolean") {
      throw new Rejection(
        `attribute ${show(key)} holds a non-scalar value at ${show(member)}`,
      );
    }
  }
}

/** Rejects content keys at any depth of an attribute list (also inside nested key-value lists). */
export function assertNoContent(list: readonly KeyValue[]): void {
  for (const { key, value } of list) {
    const kind = contentKind(key);
    if (kind === "drop") {
      throw new Rejection(
        `attribute ${show(key)} carries content and is not accepted`,
      );
    }
    if (kind === "filter") checkFilterValue(key, value);
    if (value?.kvlistValue?.values) assertNoContent(value.kvlistValue.values);
    if (value?.arrayValue?.values) {
      for (const item of value.arrayValue.values) {
        if (item.kvlistValue?.values) assertNoContent(item.kvlistValue.values);
      }
    }
  }
}

/** OTLP `AnyValue` as a plain JSON value. int64 beyond 2^53 stays a decimal string. */
export function anyValueToJson(value: AnyValue | undefined): JsonValue {
  if (value === undefined) return null;
  if (value.stringValue !== undefined) return value.stringValue;
  if (value.boolValue !== undefined) return value.boolValue;
  if (value.intValue !== undefined) {
    const n = Number(value.intValue);
    return Number.isSafeInteger(n) ? n : String(value.intValue);
  }
  if (value.doubleValue !== undefined) return value.doubleValue;
  if (value.arrayValue !== undefined) {
    return (value.arrayValue.values ?? []).map(anyValueToJson);
  }
  if (value.kvlistValue !== undefined) {
    return attributesToJson(value.kvlistValue.values ?? []);
  }
  if (value.bytesValue !== undefined) {
    return typeof value.bytesValue === "string"
      ? value.bytesValue
      : Buffer.from(value.bytesValue).toString("base64");
  }
  return null;
}

/** Attribute list as a plain object (the last duplicate key wins). */
export function attributesToJson(
  list: readonly KeyValue[],
): Record<string, JsonValue> {
  const out: Record<string, JsonValue> = {};
  for (const { key, value } of list) out[key] = anyValueToJson(value);
  return out;
}

/**
 * Splits the custody keys (`ctxflow.custody.hmac.<key>`: 64 lowercase hex, `ctxflow.custody.len.<key>`:
 * non-negative integer) out of an attributes object after checking their value types. They
 * are produced by the collector, so the semconv schema need not list them; the rest goes to it.
 */
export function splitCustody(
  attrs: Record<string, JsonValue>,
): Record<string, JsonValue> {
  const rest: Record<string, JsonValue> = {};
  for (const [key, value] of Object.entries(attrs)) {
    if (HMAC_KEY.test(key)) {
      if (typeof value !== "string" || !HMAC_VALUE.test(value)) {
        throw new Rejection(
          `attribute ${show(key)} must be 64 lowercase hex characters`,
        );
      }
    } else if (LEN_KEY.test(key)) {
      if (typeof value !== "number" || !Number.isInteger(value) || value < 0) {
        throw new Rejection(
          `attribute ${show(key)} must be a non-negative integer`,
        );
      }
    } else {
      rest[key] = value;
    }
  }
  return rest;
}

/** Strings with U+0000 cannot be stored as `jsonb`: refuse them at the boundary. */
export function assertNoNul(value: JsonValue): void {
  if (typeof value === "string") {
    if (value.includes("\u0000"))
      throw new Rejection("strings must not contain U+0000");
  } else if (Array.isArray(value)) {
    value.forEach(assertNoNul);
  } else if (typeof value === "object" && value !== null) {
    for (const [key, member] of Object.entries(value)) {
      if (key.includes("\u0000"))
        throw new Rejection("strings must not contain U+0000");
      assertNoNul(member);
    }
  }
}
