import { z } from "zod";

/**
 * Shape of a decoded `ExportTraceServiceRequest`, the same for the protobuf decoder
 * (`decodeTraceRequestProto`) and for OTLP/JSON: field names are the JSON mapping (camelCase),
 * 64-bit integers are decimal strings or numbers, ids are hex strings (JSON) or bytes (protobuf).
 * Unknown fields are dropped. Parsing is the only place an untrusted body becomes typed data.
 */

/** `fixed64` Unix time in nanoseconds: a decimal string in 0..2^64-1 (JSON may send a number). */
const unixNano = z
  .union([z.string().regex(/^\d+$/), z.number().int().min(0)])
  .transform((value) => String(value))
  .refine((value) => BigInt(value) <= BigInt(2) ** BigInt(64) - BigInt(1), {
    message: "timestamp out of range",
  });
const uint32 = z.number().int().min(0).max(0xffffffff);
const enumNumber = z.number().int();

const hexId = (bytes: number) =>
  z.union([
    z.string().regex(new RegExp(`^(?:[0-9a-fA-F]{${bytes * 2}})?$`)),
    z
      .instanceof(Uint8Array)
      .refine((value) => value.length === 0 || value.length === bytes)
      .transform((value) => Buffer.from(value).toString("hex")),
  ]);

/**
 * A list whose items are checked one by one, stopping at the first invalid item with one issue
 * (path and message of the item's first issue). `z.array` collects one issue per invalid item,
 * 1 to 3 KB each, so a body of thousands of empty or invalid items would build a very large error.
 */
function list<T extends z.ZodType>(item: T) {
  return z.array(z.unknown()).transform((values, ctx): z.output<T>[] => {
    const out: z.output<T>[] = [];
    for (let i = 0; i < values.length; i++) {
      const parsed = item.safeParse(values[i]);
      if (!parsed.success) {
        const first = parsed.error.issues[0];
        ctx.addIssue({
          code: "custom",
          message: first?.message ?? "invalid",
          path: [i, ...(first?.path ?? [])],
        });
        return z.NEVER;
      }
      out.push(parsed.data);
    }
    return out;
  });
}

/** One OTLP `AnyValue`: exactly the members we understand, as in the JSON mapping. */
export interface AnyValue {
  stringValue?: string;
  boolValue?: boolean;
  intValue?: string | number;
  doubleValue?: number;
  arrayValue?: { values?: AnyValue[] };
  kvlistValue?: { values?: KeyValue[] };
  bytesValue?: string | Uint8Array;
}
export interface KeyValue {
  key: string;
  value?: AnyValue;
}

const anyValue: z.ZodType<AnyValue> = z.lazy(() =>
  z.object({
    stringValue: z.string().optional(),
    boolValue: z.boolean().optional(),
    intValue: z
      .union([z.string().regex(/^-?\d+$/), z.number().int()])
      .optional(),
    doubleValue: z.number().optional(),
    arrayValue: z.object({ values: list(anyValue).optional() }).optional(),
    kvlistValue: z.object({ values: list(keyValue).optional() }).optional(),
    bytesValue: z.union([z.string(), z.instanceof(Uint8Array)]).optional(),
  }),
);
const keyValue: z.ZodType<KeyValue> = z.lazy(() =>
  z.object({ key: z.string(), value: anyValue.optional() }),
);
const attributes = list(keyValue).default([]);

const event = z.object({
  timeUnixNano: unixNano.default("0"),
  name: z.string().default(""),
  attributes,
  droppedAttributesCount: uint32.default(0),
});
const link = z.object({
  traceId: hexId(16).default(""),
  spanId: hexId(8).default(""),
  traceState: z.string().default(""),
  attributes,
  droppedAttributesCount: uint32.default(0),
  flags: uint32.default(0),
});
const span = z.object({
  traceId: hexId(16).default(""),
  spanId: hexId(8).default(""),
  parentSpanId: hexId(8).default(""),
  traceState: z.string().default(""),
  flags: uint32.default(0),
  name: z.string().default(""),
  kind: enumNumber.default(0),
  startTimeUnixNano: unixNano.default("0"),
  endTimeUnixNano: unixNano.default("0"),
  attributes,
  droppedAttributesCount: uint32.default(0),
  events: list(event).default([]),
  droppedEventsCount: uint32.default(0),
  links: list(link).default([]),
  droppedLinksCount: uint32.default(0),
  status: z
    .object({
      message: z.string().default(""),
      code: enumNumber.default(0),
    })
    .default({ message: "", code: 0 }),
});
const scopeSpans = z.object({
  scope: z
    .object({
      name: z.string().default(""),
      version: z.string().default(""),
      attributes,
      droppedAttributesCount: uint32.default(0),
    })
    .default({
      name: "",
      version: "",
      attributes: [],
      droppedAttributesCount: 0,
    }),
  spans: list(span).default([]),
  schemaUrl: z.string().default(""),
});
const resourceSpans = z.object({
  resource: z
    .object({ attributes, droppedAttributesCount: uint32.default(0) })
    .default({ attributes: [], droppedAttributesCount: 0 }),
  scopeSpans: list(scopeSpans).default([]),
  schemaUrl: z.string().default(""),
});

export const traceRequestSchema = z.object({
  resourceSpans: list(resourceSpans).default([]),
});

export type TraceRequest = z.output<typeof traceRequestSchema>;
export type OtlpSpan = z.output<typeof span>;
