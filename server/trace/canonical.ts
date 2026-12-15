/**
 * The compatibility step of the projection: a span in its own words (OTel GenAI, OpenInference, OpenLLMetry,
 * Langfuse, OTel core) becomes a span in ours (`ctxflow.*`). The rows are in `server/semconv/dialects/`, one file
 * per dialect. Everything after this step (`unpack.ts`) reads only `ctxflow.*`.
 *
 * Pure and per span: no other span, no state, no arrival order. It runs after the ledger, so the ledger keeps what
 * the client sent; the canonical attributes are never stored.
 *
 * For one `ctxflow.*` attribute of one span, in this order:
 * 1. ours always wins: when the span carries the attribute with a value, no row runs;
 * 2. a fixed dialect order (`DIALECTS`);
 * 3. the row order inside a dialect file;
 * 4. the first row that gives a non-empty value wins; the others are not read.
 *
 * An external attribute that has no row is ignored. The span name is read only by a row with `from: "name"`
 * (Langfuse tool and agent observations, which carry their name nowhere else).
 */
import { DIALECTS } from "../semconv/dialects";
import type {
  CompatRow,
  Condition,
  Transform,
} from "../semconv/dialects/types";
import type { Attributes, PayloadAnyValue } from "./types";
import { docIndex, nonEmpty, tokenCount } from "./values";

/** A span in the `ctxflow.*` namespace, and which dialect gave each attribute that a row added. */
export interface Canonical {
  /** The attributes of the span plus the `ctxflow.*` attributes the rows gave. */
  attributes: Attributes;
  /** `ctxflow.*` key -> name of the dialect whose row gave it. Keys the span carried itself are not here. */
  sources: ReadonlyMap<string, string>;
}

/** A row with the dialect that owns it. */
interface RowOf {
  row: CompatRow;
  dialect: string;
}

/** Rows grouped by target, in precedence order (dialect order, then row order). */
const ROWS_BY_TARGET: ReadonlyMap<string, readonly RowOf[]> = (() => {
  const byTarget = new Map<string, RowOf[]>();
  for (const dialect of DIALECTS) {
    for (const row of dialect.compat) {
      const list = byTarget.get(row.target) ?? [];
      list.push({ row, dialect: dialect.name });
      byTarget.set(row.target, list);
    }
  }
  return byTarget;
})();

/** A value that says something: not an empty text, not a value with no member. */
function hasValue(
  value: PayloadAnyValue | undefined,
): value is PayloadAnyValue {
  if (value === undefined) return false;
  if (value.stringValue !== undefined) return value.stringValue !== "";
  return (
    value.boolValue !== undefined ||
    value.intValue !== undefined ||
    value.doubleValue !== undefined ||
    value.arrayValue !== undefined ||
    value.kvlistValue !== undefined
  );
}

const text = (value: PayloadAnyValue | undefined): string | undefined =>
  nonEmpty(value?.stringValue);

/** The condition holds on the span (attributes of this span only). */
function holds(c: Condition, attributes: Attributes): boolean {
  const value = text(attributes.raw(c.key));
  if ("equals" in c) return value === c.equals;
  if ("prefix" in c) return value?.startsWith(c.prefix) === true;
  if ("present" in c) return hasValue(attributes.raw(c.key));
  return !hasValue(attributes.raw(c.key));
}

/** The text of a text or integer value. */
function scalarText(value: PayloadAnyValue): string | undefined {
  return value.intValue === undefined ? text(value) : String(value.intValue);
}

/** A number or a text of digits as a safe non-negative integer. */
function intOf(value: PayloadAnyValue): number | undefined {
  if (value.intValue !== undefined) return tokenCount(Number(value.intValue));
  if (value.doubleValue !== undefined) return tokenCount(value.doubleValue);
  const digits = text(value);
  return digits !== undefined && /^\d+$/.test(digits)
    ? tokenCount(Number(digits))
    : undefined;
}

/** The text of a value that holds a JSON object: its own text, or a key-value list as JSON. */
function objectText(value: PayloadAnyValue): string | undefined {
  if (value.stringValue !== undefined) return text(value);
  if (value.kvlistValue === undefined) return undefined;
  const members = new Map<string, unknown>();
  for (const { key, value: member } of value.kvlistValue.values) {
    const scalar =
      member.stringValue ??
      member.boolValue ??
      member.doubleValue ??
      (member.intValue === undefined ? undefined : Number(member.intValue));
    if (scalar !== undefined) members.set(key, scalar);
  }
  return JSON.stringify(Object.fromEntries(members));
}

/** An integer member of the JSON object a text holds. */
function jsonInt(value: PayloadAnyValue, field: string): number | undefined {
  const raw = text(value);
  if (raw === undefined) return undefined;
  try {
    const parsed: unknown = JSON.parse(raw);
    if (typeof parsed !== "object" || parsed === null) return undefined;
    const member: unknown = Reflect.get(parsed, field);
    return typeof member === "number" ? tokenCount(member) : undefined;
  } catch {
    return undefined;
  }
}

/** The value after a transform; undefined when the value does not fit (the row gives nothing). */
function transformed(
  value: PayloadAnyValue,
  t: Transform | undefined,
  attributes: Attributes,
): PayloadAnyValue | undefined {
  if (t === undefined || t.kind === "copy") {
    return hasValue(value) ? value : undefined;
  }
  switch (t.kind) {
    case "const":
      return { stringValue: t.value };
    case "join": {
      const left = scalarText(value);
      const other = attributes.raw(t.with);
      const right = other === undefined ? undefined : scalarText(other);
      if (left === undefined || right === undefined) return undefined;
      return { stringValue: `${left}${t.separator}${right}` };
    }
    case "to_int":
      return intValueOf(intOf(value));
    case "json_int":
      return intValueOf(jsonInt(value, t.field));
    case "json_text":
      return stringValueOf(objectText(value));
    case "strip_prefix": {
      const found = text(value);
      if (!found?.startsWith(t.prefix)) return undefined;
      return stringValueOf(nonEmpty(found.slice(t.prefix.length)));
    }
    case "enum": {
      const found = text(value);
      return found === undefined
        ? undefined
        : stringValueOf(enumOf(found, t.values));
    }
  }
}

/** The text of an enum row for `found`: an exact key, else the first key that ends with `*` and prefixes it. */
function enumOf(
  found: string,
  values: Readonly<Record<string, string>>,
): string | undefined {
  const exact = values[found];
  if (exact !== undefined) return exact;
  const prefixed = Object.entries(values).find(
    ([key]) => key.endsWith("*") && found.startsWith(key.slice(0, -1)),
  );
  return prefixed?.[1];
}

/** A string value, or undefined when there is no text. */
const stringValueOf = (s: string | undefined): PayloadAnyValue | undefined =>
  s === undefined ? undefined : { stringValue: s };

/** An int value, or undefined when there is no number. */
const intValueOf = (n: number | undefined): PayloadAnyValue | undefined =>
  n === undefined ? undefined : { intValue: String(n) };

/** Source keys of a list row (`a.{i}.b`) in a span, by position: `docIndex` bounds the position. */
function listSource(
  source: string,
  attributes: Attributes,
): Map<number, PayloadAnyValue> {
  const [head = "", tail = ""] = source.split("{i}");
  const found = new Map<number, PayloadAnyValue>();
  for (const key of attributes.keys()) {
    if (!key.startsWith(head) || !key.endsWith(tail)) continue;
    const at = docIndex(key.slice(head.length, key.length - tail.length));
    const value = attributes.raw(key);
    if (at !== undefined && value !== undefined) found.set(at, value);
  }
  return found;
}

/** The list a row gives: position `i` holds the transformed value of the key at `i`; the gaps are empty. */
function listValue(
  row: CompatRow,
  attributes: Attributes,
): PayloadAnyValue | undefined {
  const found = listSource(row.source, attributes);
  if (found.size === 0) return undefined;
  const items = new Map<number, PayloadAnyValue>();
  for (const [at, value] of found) {
    const out = transformed(value, row.transform, attributes);
    if (out !== undefined) items.set(at, out);
  }
  if (items.size === 0) return undefined;
  const length = Math.max(...items.keys()) + 1;
  const textual = [...items.values()].some((v) => v.stringValue !== undefined);
  const gap: PayloadAnyValue = textual ? { stringValue: "" } : {};
  return {
    arrayValue: {
      values: Array.from({ length }, (_, i) => items.get(i) ?? gap),
    },
  };
}

/** What one row gives for the span, or undefined. */
function apply(
  row: CompatRow,
  attributes: Attributes,
  resource: Attributes,
  scopeName: string,
  spanName: string,
): PayloadAnyValue | undefined {
  if (row.when?.some((c) => !holds(c, attributes)) === true) return undefined;
  if (row.from === "scope") {
    return transformed({ stringValue: scopeName }, row.transform, attributes);
  }
  if (row.from === "name") {
    return transformed({ stringValue: spanName }, row.transform, attributes);
  }
  if (row.source.includes("{i}")) return listValue(row, attributes);
  const value = (row.from === "resource" ? resource : attributes).raw(
    row.source,
  );
  return value === undefined
    ? undefined
    : transformed(value, row.transform, attributes);
}

/**
 * The span in the `ctxflow.*` namespace: its own attributes, plus each `ctxflow.*` attribute that a row of the
 * compatibility table gives and the span does not carry. `scopeName` is the name of the instrumentation scope.
 */
export function toCanonical(
  attributes: Attributes,
  resource: Attributes,
  scopeName: string,
  spanName: string,
): Canonical {
  const added = new Map<string, PayloadAnyValue>();
  const sources = new Map<string, string>();
  for (const [target, rows] of ROWS_BY_TARGET) {
    if (hasValue(attributes.raw(target))) continue;
    for (const { row, dialect } of rows) {
      const value = apply(row, attributes, resource, scopeName, spanName);
      if (value === undefined) continue;
      added.set(target, value);
      sources.set(target, dialect);
      break;
    }
  }
  return {
    attributes: added.size === 0 ? attributes : attributes.with(added),
    sources,
  };
}
