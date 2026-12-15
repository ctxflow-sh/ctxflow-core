import {
  MAX_ATTRIBUTES,
  MAX_RESOURCE_SCOPES,
  MAX_SPANS,
  Rejection,
  TooLarge,
  getIngestLimits,
} from "./attributes";
import type { WireFormat } from "./index";

/*
 * Allocation-free scans of a request body, run before decoding. A message costs 2 bytes in
 * protobuf and an object 2 in JSON, but decoding turns each into several JS objects, so the body
 * size cap alone does not bound memory. The scans count the elements, in total
 * (`CTXFLOW_INGEST_MAX_ELEMENTS`) and by kind (the caps below), and stop at the first one over; they do
 * not validate (the decoder does).
 */

/** Counters of the per-kind caps. Resources and scopes share one: they are the cheapest element. */
const Kind = {
  /** Resource spans and scope spans. */
  Containers: 0,
  Spans: 1,
  Events: 2,
  Links: 3,
  /** Key-values. In JSON, also the items of an array. */
  Entries: 4,
  /** Resource and scope. */
  Headers: 5,
  /** AnyValue. */
  Values: 6,
  /** ArrayValue and KeyValueList. */
  Lists: 7,
  Statuses: 8,
  /** JSON only: items of a list under a field this core does not read. */
  Other: 9,
  /** Index of the total in the counters. */
  Total: 10,
} as const;
type Kind = (typeof Kind)[keyof typeof Kind];

/** Most of each kind in one request: what a request inside the limits of `attributes.ts` can hold. */
function buildKindLimits(): readonly number[] {
  const { maxEvents, maxLinks } = getIngestLimits();
  return [
    MAX_RESOURCE_SCOPES,
    MAX_SPANS,
    maxEvents,
    maxLinks,
    MAX_ATTRIBUTES,
    MAX_RESOURCE_SCOPES,
    MAX_ATTRIBUTES,
    MAX_ATTRIBUTES,
    MAX_SPANS,
    10_000,
  ];
}

/** Built on first use, once per process: the limits come from the environment. */
let kindLimits: readonly number[] | undefined;

function kindLimitsOnce(): readonly number[] {
  kindLimits ??= buildKindLimits();
  return kindLimits;
}

function tooMany(): TooLarge {
  return new TooLarge("request has too many elements");
}

/** Counts one element in the total; throws {@link TooLarge} over the element limit. */
function countTotal(counts: Int32Array): void {
  if (++counts[Kind.Total]! > getIngestLimits().maxElements) throw tooMany();
}

/** Counts one element of `kind` and of the total; throws {@link TooLarge} over a cap. */
function count(counts: Int32Array, kind: number): void {
  if (++counts[kind]! > kindLimitsOnce()[kind]!) throw tooMany();
  countTotal(counts);
}

const QUOTE = 0x22;
const BACKSLASH = 0x5c;
const COLON = 0x3a;
const OPEN_BRACE = 0x7b;
const CLOSE_BRACE = 0x7d;
const OPEN_BRACKET = 0x5b;
const CLOSE_BRACKET = 0x5d;

/** The list fields of the OTLP JSON mapping (camelCase) and the kind of their items. */
const JSON_LISTS: readonly { name: Uint8Array; kind: Kind }[] = [
  { name: Buffer.from("resourceSpans"), kind: Kind.Containers },
  { name: Buffer.from("scopeSpans"), kind: Kind.Containers },
  { name: Buffer.from("spans"), kind: Kind.Spans },
  { name: Buffer.from("events"), kind: Kind.Events },
  { name: Buffer.from("links"), kind: Kind.Links },
  { name: Buffer.from("attributes"), kind: Kind.Entries },
  { name: Buffer.from("values"), kind: Kind.Entries },
];

/**
 * Deepest container nesting of a JSON body: four per `AnyValue` level (key-value, value, list
 * object, list) for 32 levels, the outer levels and some margin. Deeper is refused later anyway.
 */
const MAX_JSON_DEPTH = 200;

/** The kind of the items of the list under the object key `body[start, end)`. */
function listKind(body: Uint8Array, start: number, end: number): Kind {
  for (const { name, kind } of JSON_LISTS) {
    if (name.length !== end - start) continue;
    let same = true;
    for (let i = 0; same && i < name.length; i++)
      same = body[start + i] === name[i];
    if (same) return kind;
  }
  return Kind.Other;
}

/** Index of the closing quote of the string that starts at `start` (`body.length` if unclosed). */
function closingQuote(body: Uint8Array, start: number): number {
  let i = start;
  while (i < body.length && body[i] !== QUOTE) {
    if (body[i] === BACKSLASH) i++;
    i++;
  }
  return i;
}

/** Whether the next non-whitespace byte at or after `from` is a colon: the string was a key. */
function isKey(body: Uint8Array, from: number): boolean {
  let next = from;
  while (
    next < body.length &&
    (body[next] === 0x20 ||
      body[next] === 0x0a ||
      body[next] === 0x0d ||
      body[next] === 0x09)
  )
    next++;
  return body[next] === COLON;
}

/** Whether `body[start, end)` holds a backslash. */
function hasBackslash(body: Uint8Array, start: number, end: number): boolean {
  for (let i = start; i < end; i++) if (body[i] === BACKSLASH) return true;
  return false;
}

/** Counts a container opened at `depth` and records the kind of its items in `stack`. */
function openContainer(
  counts: Int32Array,
  stack: Int8Array,
  depth: number,
  isList: boolean,
  pending: Kind,
): void {
  // The parent's item kind when it is a list (an item is counted by kind), -1 when an object.
  const parent = depth > 0 ? stack[depth - 1]! : -1;
  if (parent >= 0) count(counts, parent);
  else countTotal(counts);
  if (depth >= MAX_JSON_DEPTH)
    throw new Rejection("attribute value is nested too deeply");
  // A list under an object key holds the items of that key; a list inside a list, `Other`.
  const items = parent >= 0 ? Kind.Other : pending;
  stack[depth] = isList ? items : -1;
}

/**
 * Counts the objects and arrays of a JSON body outside strings, and the items of each list field
 * of the OTLP mapping by kind. An object key written with an escape is refused: the fields of OTLP
 * are plain ASCII names, and an escaped spelling would hide a list from the count.
 */
function scanJson(body: Uint8Array): void {
  const counts = new Int32Array(Kind.Total + 1);
  // Per open container: the kind of its items when it is a list, -1 for an object.
  const stack = new Int8Array(MAX_JSON_DEPTH);
  let depth = 0;
  let pending: Kind = Kind.Other;
  let i = 0;
  while (i < body.length) {
    const byte = body[i];
    if (byte === QUOTE) {
      const start = i + 1;
      const end = closingQuote(body, start);
      if (isKey(body, end + 1)) {
        if (hasBackslash(body, start, end))
          throw new Rejection("malformed json request");
        pending = listKind(body, start, end);
      }
      i = end;
    } else if (byte === OPEN_BRACE || byte === OPEN_BRACKET) {
      openContainer(counts, stack, depth, byte === OPEN_BRACKET, pending);
      depth++;
      pending = Kind.Other;
    } else if (byte === CLOSE_BRACE || byte === CLOSE_BRACKET) {
      if (depth > 0) depth--;
    }
    i++;
  }
}

/** A protobuf message type of the OTLP trace request: its message-typed fields, by number. */
interface MessageType {
  /** The cap that counts its messages. */
  kind: Kind;
  children: Readonly<Record<number, MessageType>>;
}

// Field numbers follow `otlp.proto` (opentelemetry-proto). `children` is filled after creation
// to close the AnyValue -> ArrayValue/KeyValueList -> AnyValue/KeyValue cycles.
const message = (kind: Kind): MessageType => ({ kind, children: {} });
const ANY_VALUE = message(Kind.Values);
const KEY_VALUE = message(Kind.Entries);
const ARRAY_VALUE = message(Kind.Lists);
const KEY_VALUE_LIST = message(Kind.Lists);
const RESOURCE = message(Kind.Headers);
const SCOPE = message(Kind.Headers);
const EVENT = message(Kind.Events);
const LINK = message(Kind.Links);
const STATUS = message(Kind.Statuses);
const SPAN = message(Kind.Spans);
const SCOPE_SPANS = message(Kind.Containers);
const RESOURCE_SPANS = message(Kind.Containers);
const REQUEST = message(Kind.Total);
const link = (type: MessageType, fields: Record<number, MessageType>): void => {
  Object.assign(type.children, fields);
};
link(KEY_VALUE, { 2: ANY_VALUE });
link(ANY_VALUE, { 5: ARRAY_VALUE, 6: KEY_VALUE_LIST });
link(ARRAY_VALUE, { 1: ANY_VALUE });
link(KEY_VALUE_LIST, { 1: KEY_VALUE });
link(RESOURCE, { 1: KEY_VALUE });
link(SCOPE, { 3: KEY_VALUE });
link(EVENT, { 3: KEY_VALUE });
link(LINK, { 4: KEY_VALUE });
link(SPAN, { 9: KEY_VALUE, 11: EVENT, 13: LINK, 15: STATUS });
link(SCOPE_SPANS, { 1: SCOPE, 2: SPAN });
link(RESOURCE_SPANS, { 1: RESOURCE, 2: SCOPE_SPANS });
link(REQUEST, { 1: RESOURCE_SPANS });

/**
 * Deepest message nesting followed. A legal request has at most about 105 levels: request,
 * resource spans, scope spans, span (4), then up to three messages per `AnyValue` level (value,
 * list, key-value) for `MAX_VALUE_DEPTH` (32) levels, and the last value. 120 leaves margin.
 * Deeper is refused later anyway, so refusing it here costs nothing.
 */
const MAX_MESSAGE_DEPTH = 120;

/** Cursor over the body: the varint reader moves `pos`. */
interface Cursor {
  body: Uint8Array;
  pos: number;
  counts: Int32Array;
}

/** Reads a varint as a number (exact up to 2^53; larger values only need to be "large"). */
function readVarint(c: Cursor): number {
  let result = 0;
  let scale = 1;
  for (let i = 0; i < 10; i++) {
    const byte = c.body[c.pos++];
    if (byte === undefined) throw new Rejection("malformed protobuf request");
    result += (byte & 0x7f) * scale;
    if (byte < 0x80) return result;
    scale *= 128;
  }
  throw new Rejection("malformed protobuf request");
}

/** Scans one length-delimited field: skips it, or counts and recurses when it is a known message. */
function scanLengthDelimited(
  c: Cursor,
  type: MessageType,
  field: number,
  end: number,
  depth: number,
): void {
  const length = readVarint(c);
  if (length > end - c.pos) throw new Rejection("malformed protobuf request");
  const child = type.children[field];
  if (child === undefined) {
    c.pos += length;
  } else {
    count(c.counts, child.kind);
    scanMessage(c, child, c.pos + length, depth + 1);
  }
}

/** Scans the fields of one message in `[c.pos, end)`, recursing into the known message fields. */
function scanMessage(
  c: Cursor,
  type: MessageType,
  end: number,
  depth: number,
): void {
  if (depth > MAX_MESSAGE_DEPTH)
    throw new Rejection("attribute value is nested too deeply");
  while (c.pos < end) {
    const tag = readVarint(c);
    const wire = tag % 8;
    if (wire === 0) readVarint(c);
    else if (wire === 1) c.pos += 8;
    else if (wire === 5) c.pos += 4;
    else if (wire === 2)
      scanLengthDelimited(c, type, Math.floor(tag / 8), end, depth);
    else throw new Rejection("malformed protobuf request");
    if (c.pos > end) throw new Rejection("malformed protobuf request");
  }
}

/** Counts the messages of a protobuf `ExportTraceServiceRequest` by its wire format. */
function scanProtobuf(body: Uint8Array): void {
  const counts = new Int32Array(Kind.Total + 1);
  scanMessage({ body, pos: 0, counts }, REQUEST, body.length, 1);
}

/**
 * Throws {@link TooLarge} over `CTXFLOW_INGEST_MAX_ELEMENTS` elements or a per-kind cap, and
 * {@link Rejection} for malformed protobuf. Linear in the body size, no allocation per element.
 */
export function assertElementBudget(
  body: Uint8Array,
  format: WireFormat,
): void {
  if (format === "json") scanJson(body);
  else scanProtobuf(body);
}
