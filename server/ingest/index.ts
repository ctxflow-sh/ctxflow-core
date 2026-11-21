/**
 * OTLP trace ingestion (M05 T8): decode (protobuf or JSON), custody guard, semconv validation,
 * canonical ledger spans. Pure functions; the HTTP route and the ledger call them.
 */
import Ajv2020 from "ajv/dist/2020";
import { ATTRIBUTES_SCHEMA } from "../semconv";
import type { JsonValue, LedgerSpan } from "../ledger";
import {
  Rejection,
  assertNoContent,
  assertNoNul,
  attributesToJson,
  splitCustody,
} from "./custody";
import { decodeTraceRequestProto } from "./otlp-proto";
import {
  traceRequestSchema,
  type KeyValue,
  type OtlpSpan,
  type TraceRequest,
} from "./otlp-schema";

export { Rejection } from "./custody";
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
  let raw: unknown;
  try {
    raw =
      format === "protobuf"
        ? decodeTraceRequestProto(body)
        : JSON.parse(Buffer.from(body).toString("utf8"));
  } catch {
    throw new Rejection(`malformed ${format} request`);
  }
  const parsed = traceRequestSchema.safeParse(raw);
  if (!parsed.success) {
    const issue = parsed.error.issues[0];
    throw new Rejection(
      `invalid ExportTraceServiceRequest${issue ? ` at ${issue.path.join(".")}` : ""}`,
    );
  }
  return parsed.data;
}

function validateSpanAttributes(
  index: number,
  attrs: Record<string, JsonValue>,
): void {
  if (validateAttributes(splitCustody(attrs))) return;
  const errors = validateAttributes.errors ?? [];
  const unknown = errors.find((e) => e.keyword === "propertyNames");
  const first = errors[0];
  const detail =
    unknown && typeof unknown.params.propertyName === "string"
      ? `attribute ${unknown.params.propertyName.slice(0, 120)} is not part of the semantic conventions`
      : `attribute ${(first?.instancePath ?? "").slice(0, 120)} ${first?.message ?? "is invalid"}`;
  throw new Rejection(`span ${index}: ${detail}`);
}

function eventTime(nanos: string): Date | null {
  const ms = Number(BigInt(nanos) / 1_000_000n);
  return ms > 0 ? new Date(ms) : null;
}

function spanPayload(
  resource: TraceRequest["resourceSpans"][number],
  scope: TraceRequest["resourceSpans"][number]["scopeSpans"][number],
  span: OtlpSpan,
  attrs: Record<string, JsonValue>,
): JsonValue {
  const list = (items: readonly KeyValue[]) => attributesToJson(items);
  return {
    resource: {
      attributes: list(resource.resource.attributes),
      droppedAttributesCount: resource.resource.droppedAttributesCount,
      schemaUrl: resource.schemaUrl,
    },
    scope: {
      name: scope.scope.name,
      version: scope.scope.version,
      attributes: list(scope.scope.attributes),
      droppedAttributesCount: scope.scope.droppedAttributesCount,
      schemaUrl: scope.schemaUrl,
    },
    span: {
      traceId: span.traceId.toLowerCase(),
      spanId: span.spanId.toLowerCase(),
      parentSpanId: span.parentSpanId.toLowerCase(),
      traceState: span.traceState,
      flags: span.flags,
      name: span.name,
      kind: span.kind,
      startTimeUnixNano: span.startTimeUnixNano,
      endTimeUnixNano: span.endTimeUnixNano,
      attributes: attrs,
      droppedAttributesCount: span.droppedAttributesCount,
      events: span.events.map((e) => ({
        timeUnixNano: e.timeUnixNano,
        name: e.name,
        attributes: list(e.attributes),
        droppedAttributesCount: e.droppedAttributesCount,
      })),
      droppedEventsCount: span.droppedEventsCount,
      links: span.links.map((l) => ({
        traceId: l.traceId.toLowerCase(),
        spanId: l.spanId.toLowerCase(),
        traceState: l.traceState,
        attributes: list(l.attributes),
        droppedAttributesCount: l.droppedAttributesCount,
        flags: l.flags,
      })),
      droppedLinksCount: span.droppedLinksCount,
      status: { code: span.status.code, message: span.status.message },
    },
  };
}

/**
 * Checks the whole request and returns the spans to append, or throws {@link Rejection}: any
 * content key anywhere (span, events, links, resource, scope), a disallowed `filter` value, a
 * status message, attributes outside the semantic conventions, or a bad id rejects everything,
 * so nothing is written.
 */
export function toLedgerSpans(request: TraceRequest): LedgerSpan[] {
  const out: LedgerSpan[] = [];
  for (const resource of request.resourceSpans) {
    assertNoContent(resource.resource.attributes);
    for (const scope of resource.scopeSpans) {
      assertNoContent(scope.scope.attributes);
      for (const span of scope.spans) {
        const index = out.length;
        assertNoContent(span.attributes);
        for (const e of span.events) assertNoContent(e.attributes);
        for (const l of span.links) assertNoContent(l.attributes);
        if (span.status.message !== "") {
          throw new Rejection(
            `span ${index}: status message is content and is not accepted`,
          );
        }
        if (
          !/^[0-9a-f]{32}$/i.test(span.traceId) ||
          /^0+$/.test(span.traceId)
        ) {
          throw new Rejection(`span ${index}: invalid trace id`);
        }
        if (!/^[0-9a-f]{16}$/i.test(span.spanId) || /^0+$/.test(span.spanId)) {
          throw new Rejection(`span ${index}: invalid span id`);
        }
        const attrs = attributesToJson(span.attributes);
        validateSpanAttributes(index, attrs);
        const payload = spanPayload(resource, scope, span, attrs);
        assertNoNul(payload);
        out.push({
          traceId: span.traceId.toLowerCase(),
          spanId: span.spanId.toLowerCase(),
          eventTime: eventTime(span.startTimeUnixNano),
          payload,
        });
      }
    }
  }
  return out;
}
