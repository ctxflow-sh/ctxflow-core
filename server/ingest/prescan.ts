import { MAX_RAW_ELEMENTS, Rejection, TooLarge } from "./attributes";
import type { WireFormat } from "./index";

/*
 * Allocation-free scans of a request body, run before decoding. A message costs 2 bytes in
 * protobuf and an object 2 in JSON, but decoding turns each into several JS objects, so the body
 * size cap alone does not bound memory. The scans count the elements and stop at
 * {@link MAX_RAW_ELEMENTS}; they do not validate (the decoder does).
 */

const QUOTE = 0x22;
const BACKSLASH = 0x5c;
const OPEN_BRACE = 0x7b;
const OPEN_BRACKET = 0x5b;

/** Counts the `{` and `[` outside strings of a JSON body; throws {@link TooLarge} over the budget. */
function scanJson(body: Uint8Array): void {
  let elements = 0;
  let inString = false;
  for (let i = 0; i < body.length; i++) {
    const byte = body[i];
    if (inString) {
      if (byte === BACKSLASH) i++;
      else if (byte === QUOTE) inString = false;
    } else if (byte === QUOTE) {
      inString = true;
    } else if (
      (byte === OPEN_BRACE || byte === OPEN_BRACKET) &&
      ++elements > MAX_RAW_ELEMENTS
    ) {
      throw new TooLarge("request has too many elements");
    }
  }
}

/** A protobuf message type of the OTLP trace request: its message-typed fields, by number. */
interface MessageType {
  children: Readonly<Record<number, MessageType>>;
}

// Field numbers follow `otlp.proto` (opentelemetry-proto). Lazy children close the
// AnyValue -> ArrayValue/KeyValueList -> AnyValue/KeyValue cycles.
const EMPTY: MessageType = { children: {} };
const ANY_VALUE: MessageType = { children: {} };
const KEY_VALUE: MessageType = { children: { 2: ANY_VALUE } };
const ARRAY_VALUE: MessageType = { children: { 1: ANY_VALUE } };
const KEY_VALUE_LIST: MessageType = { children: { 1: KEY_VALUE } };
// `children` is readonly for readers; the cycle is closed once, here.
Object.assign(ANY_VALUE.children, { 5: ARRAY_VALUE, 6: KEY_VALUE_LIST });
const RESOURCE: MessageType = { children: { 1: KEY_VALUE } };
const SCOPE: MessageType = { children: { 3: KEY_VALUE } };
const EVENT: MessageType = { children: { 3: KEY_VALUE } };
const LINK: MessageType = { children: { 4: KEY_VALUE } };
const SPAN: MessageType = {
  children: { 9: KEY_VALUE, 11: EVENT, 13: LINK, 15: EMPTY },
};
const SCOPE_SPANS: MessageType = { children: { 1: SCOPE, 2: SPAN } };
const RESOURCE_SPANS: MessageType = {
  children: { 1: RESOURCE, 2: SCOPE_SPANS },
};
const REQUEST: MessageType = { children: { 1: RESOURCE_SPANS } };

/**
 * Deepest message nesting followed: request, resource spans, scope spans, span and key-value,
 * then three messages per `AnyValue` level (value, list, key-value), up to `MAX_VALUE_DEPTH`
 * (32) levels, with some margin. Deeper is refused later anyway.
 */
const MAX_MESSAGE_DEPTH = 120;

/** Cursor over the body: the varint reader moves `pos`. */
interface Cursor {
  body: Uint8Array;
  pos: number;
  elements: number;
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
    const field = Math.floor(tag / 8);
    if (wire === 0) {
      readVarint(c);
    } else if (wire === 1) {
      c.pos += 8;
    } else if (wire === 5) {
      c.pos += 4;
    } else if (wire === 2) {
      const length = readVarint(c);
      if (length > end - c.pos)
        throw new Rejection("malformed protobuf request");
      const child = type.children[field];
      if (child === undefined) {
        c.pos += length;
      } else {
        if (++c.elements > MAX_RAW_ELEMENTS)
          throw new TooLarge("request has too many elements");
        const childEnd = c.pos + length;
        scanMessage(c, child, childEnd, depth + 1);
      }
    } else {
      throw new Rejection("malformed protobuf request");
    }
    if (c.pos > end) throw new Rejection("malformed protobuf request");
  }
}

/** Counts the messages of a protobuf `ExportTraceServiceRequest` by its wire format. */
function scanProtobuf(body: Uint8Array): void {
  scanMessage({ body, pos: 0, elements: 0 }, REQUEST, body.length, 1);
}

/**
 * Throws {@link TooLarge} when a request body holds more than {@link MAX_RAW_ELEMENTS} messages
 * (protobuf) or objects and arrays (JSON), and {@link Rejection} for protobuf that is not
 * well-formed. Linear in the body size, no allocation per element.
 */
export function assertElementBudget(
  body: Uint8Array,
  format: WireFormat,
): void {
  if (format === "json") scanJson(body);
  else scanProtobuf(body);
}
