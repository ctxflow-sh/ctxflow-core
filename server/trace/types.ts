/**
 * Types of the span ingest: the ledger payloads read back from jsonb with zod, the attribute
 * reader and the artifact reference a step names.
 */
import { z } from "zod";
import type { JsonValue } from "../ledger";

// --- Ledger payloads, read back from jsonb with zod (no casts) ---

export interface PayloadAnyValue {
  stringValue?: string;
  boolValue?: boolean;
  /** Always a decimal string in the ledger. */
  intValue?: string;
  doubleValue?: number;
  arrayValue?: { values: PayloadAnyValue[] };
  kvlistValue?: { values: PayloadKeyValue[] };
  bytesValue?: string;
}
export interface PayloadKeyValue {
  key: string;
  value: PayloadAnyValue;
}

const anyValue: z.ZodType<PayloadAnyValue> = z.lazy(() =>
  z.object({
    stringValue: z.string().optional(),
    boolValue: z.boolean().optional(),
    intValue: z.string().optional(),
    doubleValue: z.number().optional(),
    arrayValue: z.object({ values: z.array(anyValue) }).optional(),
    kvlistValue: z.object({ values: z.array(keyValue) }).optional(),
    bytesValue: z.string().optional(),
  }),
);
const keyValue: z.ZodType<PayloadKeyValue> = z.lazy(() =>
  z.object({ key: z.string(), value: anyValue }),
);
const attributeList = z.array(keyValue);

const spanPayloadSchema = z.object({
  traceId: z.string(),
  spanId: z.string(),
  parentSpanId: z.string(),
  /** OTLP span flags; bit 0x200 says the parent is remote. */
  flags: z.number().default(0),
  name: z.string(),
  kind: z.number(),
  startTimeUnixNano: z.string(),
  endTimeUnixNano: z.string(),
  attributes: attributeList,
  /** Links as the ingest validated them (lowercase hex ids), without their content attributes. */
  links: z
    .array(
      z.object({
        traceId: z.string(),
        spanId: z.string(),
        traceState: z.string().default(""),
        attributes: attributeList.default([]),
      }),
    )
    .default([]),
  /** Not loaded by the normalizer (see `loadSpans`); the span append (`normalizeSpan`) reads them from the whole payload. */
  events: z
    .array(
      z.object({
        timeUnixNano: z.string(),
        name: z.string(),
        attributes: attributeList,
      }),
    )
    .default([]),
  status: z.object({ code: z.number() }),
});
export type SpanPayload = z.infer<typeof spanPayloadSchema>;

/** Payload of a `span` event of the ledger. */
export const spanEventSchema = z.object({
  resource_hash: z.string(),
  scope_hash: z.string(),
  span: spanPayloadSchema,
});

export const resourcePayloadSchema = z.object({
  attributes: attributeList,
  schemaUrl: z.string(),
});
export type ResourcePayload = z.infer<typeof resourcePayloadSchema>;

export const scopePayloadSchema = z.object({
  name: z.string(),
  version: z.string(),
  attributes: attributeList,
  schemaUrl: z.string(),
});
export type ScopePayload = z.infer<typeof scopePayloadSchema>;

/** Typed reader of an attribute list (first occurrence of a key wins). */
export class Attributes {
  private readonly values = new Map<string, PayloadAnyValue>();

  constructor(list: readonly PayloadKeyValue[]) {
    for (const { key, value } of list) {
      if (!this.values.has(key)) this.values.set(key, value);
    }
  }

  has(key: string): boolean {
    return this.values.has(key);
  }

  keys(): IterableIterator<string> {
    return this.values.keys();
  }

  /** The value of a key as it arrived; undefined when the key is absent. */
  raw(key: string): PayloadAnyValue | undefined {
    return this.values.get(key);
  }

  /** A copy with `extra` set: a key the copy already has takes the value of `extra`. */
  with(extra: ReadonlyMap<string, PayloadAnyValue>): Attributes {
    const copy = new Attributes([]);
    for (const [key, value] of this.values) copy.values.set(key, value);
    for (const [key, value] of extra) copy.values.set(key, value);
    return copy;
  }

  string(key: string): string | undefined {
    return this.values.get(key)?.stringValue;
  }

  bool(key: string): boolean | undefined {
    return this.values.get(key)?.boolValue;
  }

  /** Int or double as a number; an int outside the safe range is `undefined`. */
  number(key: string): number | undefined {
    const value = this.values.get(key);
    if (value?.doubleValue !== undefined) return value.doubleValue;
    if (value?.intValue === undefined) return undefined;
    const n = Number(value.intValue);
    return Number.isSafeInteger(n) ? n : undefined;
  }

  /** The `AnyValue` as plain JSON (`stringValue: "a"` becomes `"a"`). */
  json(key: string): JsonValue | undefined {
    const value = this.values.get(key);
    return value === undefined ? undefined : anyValueToJson(value);
  }
}

function anyValueToJson(value: PayloadAnyValue): JsonValue {
  if (value.stringValue !== undefined) return value.stringValue;
  if (value.boolValue !== undefined) return value.boolValue;
  if (value.intValue !== undefined) return value.intValue;
  if (value.doubleValue !== undefined) return value.doubleValue;
  if (value.arrayValue !== undefined) {
    return value.arrayValue.values.map(anyValueToJson);
  }
  if (value.kvlistValue !== undefined) {
    return Object.fromEntries(
      value.kvlistValue.values.map((kv) => [kv.key, anyValueToJson(kv.value)]),
    );
  }
  if (value.bytesValue !== undefined) return value.bytesValue;
  return null;
}

/**
 * An artifact version a step names: its identity `(kind, ref)` and what tells its version (label,
 * else hash). `kind` is `document`, `chunk`, `record`, a kind a client declared, or `''` for a plain
 * value (7-2b), which `artifact_plain_match` matches at read time.
 */
export interface ArtifactRefDraft {
  kind: string;
  /** The id; `boundKeys` bounds it, so it is the stored `artifact_ref`. */
  ref: string;
  /** Declared version label (`source_version`, record version). */
  versionLabel?: string;
  hash?: string;
  /**
   * Place in the list the span declared, empty ids included (a generic step; the position of a pair
   * of an explicit derivation). Absent for the artifacts of an `ingest.*` span: their lists have no gaps.
   * Only the span append (`span_artifact_ref`) reads it.
   */
  slot?: number;
}
