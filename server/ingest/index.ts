/**
 * OTLP trace ingestion (M05 T8): decode (protobuf or JSON), custody guard, semconv validation,
 * canonical ledger spans. Pure functions; the HTTP route and the ledger call them.
 */
import Ajv2020 from "ajv/dist/2020.js";
import { ATTRIBUTES_SCHEMA } from "../semconv";
import type { JsonValue, LedgerBatch } from "../ledger";
import {
  Rejection,
  TooLarge,
  assertNoContent,
  MAX_EVENTS,
  MAX_LINKS,
  MAX_SPANS,
  assertRawCounts,
  assertStorable,
  attributesToJson,
  attributesToPayload,
  type AttributeCounter,
} from "./custody";
import { decodeTraceRequestProto } from "./otlp-proto";
import {
  traceRequestSchema,
  type KeyValue,
  type OtlpSpan,
  type TraceRequest,
} from "./otlp-schema";

export { MAX_SPANS, Rejection, TooLarge } from "./custody";
export {
  OTLP_PROTO_VERSION,
  encodeRpcStatusProto,
  encodeTraceResponseProto,
} from "./otlp-proto";

export type WireFormat = "protobuf" | "json";

const validateAttributes = new Ajv2020().compile(ATTRIBUTES_SCHEMA);

/** Decodes a request body into the typed OTLP model. Throws {@link Rejection} when malformed. */
export function decodeTraceRequest(
  body: Uint8Array,
  format: WireFormat,
): TraceRequest {
  try {
    const raw: unknown =
      format === "protobuf"
        ? decodeTraceRequestProto(body)
        : JSON.parse(Buffer.from(body).toString("utf8"));
    assertRawCounts(raw);
    const parsed = traceRequestSchema.safeParse(raw);
    if (parsed.success) return parsed.data;
    const issue = parsed.error.issues[0];
    throw new Rejection(
      `invalid ExportTraceServiceRequest${issue ? ` at ${issue.path.join(".")}` : ""}`,
    );
  } catch (error) {
    if (error instanceof Rejection) throw error;
    // Malformed input, or nesting so deep that a parser ran out of stack.
    throw new Rejection(`malformed ${format} request`);
  }
}

/** Checks an attribute list against the semantic conventions; `where` names it in the error. */
function validateList(where: string, list: readonly KeyValue[]): void {
  if (validateAttributes(attributesToJson(list))) return;
  const errors = validateAttributes.errors ?? [];
  const unknown = errors.find((e) => e.keyword === "propertyNames");
  const first = errors[0];
  const detail =
    unknown && typeof unknown.params.propertyName === "string"
      ? `attribute ${unknown.params.propertyName.slice(0, 120)} is not part of the semantic conventions`
      : `attribute ${(first?.instancePath ?? "").slice(0, 120)} ${first?.message ?? "is invalid"}`;
  throw new Rejection(`${where}: ${detail}`);
}

function checkAttributes(
  where: string,
  list: readonly KeyValue[],
  counter: AttributeCounter,
): void {
  assertNoContent(list, counter);
  validateList(where, list);
}

function validId(id: string, bytes: number): boolean {
  return id.length === bytes * 2 && /^[0-9a-f]+$/.test(id) && !/^0+$/.test(id);
}

function spanBody(span: OtlpSpan, where: string): JsonValue {
  const traceId = span.traceId.toLowerCase();
  const spanId = span.spanId.toLowerCase();
  const parentSpanId = span.parentSpanId.toLowerCase();
  if (!validId(traceId, 16)) throw new Rejection(`${where}: invalid trace id`);
  if (!validId(spanId, 8)) throw new Rejection(`${where}: invalid span id`);
  if (parentSpanId !== "" && !validId(parentSpanId, 8)) {
    throw new Rejection(`${where}: invalid parent span id`);
  }
  return {
    traceId,
    spanId,
    parentSpanId,
    traceState: span.traceState,
    flags: span.flags,
    name: span.name,
    kind: span.kind,
    startTimeUnixNano: span.startTimeUnixNano,
    endTimeUnixNano: span.endTimeUnixNano,
    attributes: attributesToPayload(span.attributes),
    droppedAttributesCount: span.droppedAttributesCount,
    events: span.events.map((e) => ({
      timeUnixNano: e.timeUnixNano,
      name: e.name,
      attributes: attributesToPayload(e.attributes),
      droppedAttributesCount: e.droppedAttributesCount,
    })),
    droppedEventsCount: span.droppedEventsCount,
    links: span.links.map((l, i) => {
      const linkTrace = l.traceId.toLowerCase();
      const linkSpan = l.spanId.toLowerCase();
      if (!validId(linkTrace, 16) || !validId(linkSpan, 8)) {
        throw new Rejection(`${where}: invalid id in link ${i}`);
      }
      return {
        traceId: linkTrace,
        spanId: linkSpan,
        traceState: l.traceState,
        attributes: attributesToPayload(l.attributes),
        droppedAttributesCount: l.droppedAttributesCount,
        flags: l.flags,
      };
    }),
    droppedLinksCount: span.droppedLinksCount,
    status: { code: span.status.code, message: span.status.message },
  };
}

/** Counts spans, events and links before any body is built; over a cap is {@link TooLarge}. */
function assertCounts(request: TraceRequest): void {
  let spans = 0;
  let events = 0;
  let links = 0;
  for (const resource of request.resourceSpans) {
    for (const scope of resource.scopeSpans) {
      spans += scope.spans.length;
      for (const span of scope.spans) {
        events += span.events.length;
        links += span.links.length;
      }
      if (spans > MAX_SPANS) throw new TooLarge("too many spans");
      if (events > MAX_EVENTS) throw new TooLarge("too many span events");
      if (links > MAX_LINKS) throw new TooLarge("too many span links");
    }
  }
}

/**
 * Checks the whole request and returns what to append, or throws {@link Rejection} (400) or
 * {@link TooLarge} (413). Any content key at any depth of any attribute (span, events, links,
 * resource, scope), a disallowed `filter` value, a non-empty status message, attributes outside
 * the semantic conventions, a bad id or timestamp, or an unstorable string rejects everything,
 * so nothing is written. Counts (spans, events, links) are capped first. Equal resources and scopes are deduplicated by the ledger (by content hash).
 */
export function toLedgerBatch(request: TraceRequest): LedgerBatch {
  assertCounts(request);
  const resources: JsonValue[] = [];
  const scopes: JsonValue[] = [];
  const spans: LedgerBatch["spans"][number][] = [];
  const counter: AttributeCounter = { count: 0 };
  for (const resource of request.resourceSpans) {
    checkAttributes("resource", resource.resource.attributes, counter);
    const resourcePayload: JsonValue = {
      attributes: attributesToPayload(resource.resource.attributes),
      droppedAttributesCount: resource.resource.droppedAttributesCount,
      schemaUrl: resource.schemaUrl,
    };
    resources.push(resourcePayload);
    const resourceRef = resources.length - 1;
    for (const scope of resource.scopeSpans) {
      checkAttributes("scope", scope.scope.attributes, counter);
      const scopePayload: JsonValue = {
        name: scope.scope.name,
        version: scope.scope.version,
        attributes: attributesToPayload(scope.scope.attributes),
        droppedAttributesCount: scope.scope.droppedAttributesCount,
        schemaUrl: scope.schemaUrl,
      };
      scopes.push(scopePayload);
      const scopeRef = scopes.length - 1;
      for (const span of scope.spans) {
        const where = `span ${spans.length}`;
        if (spans.length >= MAX_SPANS) throw new TooLarge("too many spans");
        checkAttributes(where, span.attributes, counter);
        span.events.forEach((e, i) =>
          checkAttributes(`${where} event ${i}`, e.attributes, counter),
        );
        span.links.forEach((l, i) =>
          checkAttributes(`${where} link ${i}`, l.attributes, counter),
        );
        if (span.status.message !== "") {
          throw new Rejection(
            `${where}: status message is content and is not accepted`,
          );
        }
        const body = spanBody(span, where);
        assertStorable(body);
        spans.push({
          resource: resourceRef,
          scope: scopeRef,
          span: body,
        });
      }
    }
  }
  resources.forEach(assertStorable);
  scopes.forEach(assertStorable);
  return { resources, scopes, spans };
}
