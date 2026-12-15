/**
 * Small builders for the OTLP/JSON of the demo sample: a seeded random source, attribute
 * encoding and a span list that is grouped into an `ExportTraceServiceRequest`. No wall clock and
 * no `Math.random`: the same calls always give the same bytes.
 */

/** A scalar attribute value. */
type Scalar = string | number | boolean;
/** An attribute value: a scalar or a list of strings or numbers. */
type AttrValue = Scalar | readonly string[] | readonly number[];
/** Attributes of a span; an `undefined` value is left out. */
export type Attrs = Record<string, AttrValue | undefined>;

interface AnyValueJson {
  stringValue?: string;
  intValue?: string;
  doubleValue?: number;
  boolValue?: boolean;
  arrayValue?: { values: AnyValueJson[] };
}

interface KeyValueJson {
  key: string;
  value: AnyValueJson;
}

/** Deterministic random source (mulberry32). */
export interface Rng {
  /** A float in [0, 1). */
  next(): number;
  /** An integer in [min, max]. */
  int(min: number, max: number): number;
  /** One member of a non-empty list. */
  pick<T>(items: readonly T[]): T;
  /** A lowercase hex string of `length` characters. */
  hex(length: number): string;
}

/** Seeded random source. */
export function createRng(seed: number): Rng {
  let state = seed >>> 0;
  const next = (): number => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  const int = (min: number, max: number): number =>
    min + Math.floor(next() * (max - min + 1));
  return {
    next,
    int,
    pick: <T>(items: readonly T[]): T => {
      const item = items[int(0, items.length - 1)];
      if (item === undefined) throw new Error("pick from an empty list");
      return item;
    },
    hex: (length: number): string =>
      Array.from({ length }, () => int(0, 15).toString(16)).join(""),
  };
}

function anyValue(value: Scalar): AnyValueJson {
  if (typeof value === "string") return { stringValue: value };
  if (typeof value === "boolean") return { boolValue: value };
  return Number.isInteger(value)
    ? { intValue: String(value) }
    : { doubleValue: value };
}

/** The OTLP key-value list of `attrs`, in key order. */
function encodeAttrs(attrs: Attrs): KeyValueJson[] {
  const list: KeyValueJson[] = [];
  for (const key of Object.keys(attrs).sort()) {
    const value = attrs[key];
    if (value === undefined) continue;
    if (typeof value === "object") {
      const items: readonly Scalar[] = value;
      if (items.length === 0) continue;
      list.push({
        key,
        value: { arrayValue: { values: items.map((v) => anyValue(v)) } },
      });
    } else {
      list.push({ key, value: anyValue(value) });
    }
  }
  return list;
}

/** OTLP span kinds the sample uses. */
export const KIND = { internal: 1, server: 2, client: 3 } as const;

/** One span of the sample; times are milliseconds from the start of the fixture. */
export interface SampleSpan {
  service: string;
  traceId: string;
  spanId: string;
  parentSpanId?: string;
  name: string;
  kind: number;
  startMs: number;
  endMs: number;
  attrs: Attrs;
  /** Set on a failed span: the status message. */
  error?: string;
  /** The `exception` event of a failed span: type and message. */
  exception?: { type: string; message: string };
}

const nanos = (ms: number): string =>
  String(BigInt(Math.round(ms * 1000)) * 1000n);

/** Resource attributes shared by every service of the sample. */
const RESOURCE = {
  "telemetry.sdk.name": "opentelemetry",
  "telemetry.sdk.language": "python",
} as const;

function encodeSpan(span: SampleSpan): Record<string, unknown> {
  const failed = span.error !== undefined;
  return {
    traceId: span.traceId,
    spanId: span.spanId,
    parentSpanId: span.parentSpanId ?? "",
    name: span.name,
    kind: span.kind,
    startTimeUnixNano: nanos(span.startMs),
    endTimeUnixNano: nanos(span.endMs),
    attributes: encodeAttrs(span.attrs),
    status: failed ? { code: 2, message: span.error } : { code: 0 },
    events:
      span.exception === undefined
        ? []
        : [
            {
              timeUnixNano: nanos(span.endMs),
              name: "exception",
              attributes: encodeAttrs({
                "exception.type": span.exception.type,
                "exception.message": span.exception.message,
              }),
            },
          ],
  };
}

/** Groups the spans by service into one `ExportTraceServiceRequest` (OTLP/JSON). */
export function toRequest(
  spans: readonly SampleSpan[],
  semconvVersion: string,
): { resourceSpans: unknown[] } {
  const byService = new Map<string, SampleSpan[]>();
  const sorted = [...spans].sort(
    (a, b) => a.startMs - b.startMs || a.spanId.localeCompare(b.spanId),
  );
  for (const span of sorted) {
    byService.set(span.service, [...(byService.get(span.service) ?? []), span]);
  }
  return {
    resourceSpans: [...byService].map(([service, list]) => ({
      resource: {
        attributes: encodeAttrs({
          ...RESOURCE,
          "service.name": service,
          "ctxflow.semconv.version": semconvVersion,
        }),
      },
      scopeSpans: [
        { scope: { name: "ctxflow-otel" }, spans: list.map(encodeSpan) },
      ],
    })),
  };
}
