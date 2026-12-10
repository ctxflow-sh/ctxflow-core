import type { spanEvent, spanLink } from "../db/schema";
import type { JsonValue } from "../ledger";
import {
  Attributes,
  type PayloadKeyValue,
  type ResourcePayload,
  type ScopePayload,
  type SpanPayload,
} from "../normalize/types";
import { nanoToTimestamp, nonEmpty } from "../normalize/values";
import { toCanonical } from "./canonical";
import {
  unpack,
  type SpanChunkRow,
  type SpanColumns,
  type SpanDocumentRow,
} from "./unpack";
import type { ArtifactPairRow, ArtifactRefRow } from "./unpack-step";

const orNull = <T>(value: T | undefined): T | null => value ?? null;

/** A row of `span_link`, before the span id is known. */
type SpanLinkValues = Pick<
  typeof spanLink.$inferInsert,
  "position" | "linkedTraceId" | "linkedSpanId" | "traceState" | "attributes"
>;

/** A row of `span_event`, before the span id is known. */
type SpanEventValues = Pick<
  typeof spanEvent.$inferInsert,
  | "position"
  | "name"
  | "time"
  | "exceptionType"
  | "exceptionMessage"
  | "attributes"
>;

export interface NormalizedSpan {
  columns: SpanColumns;
  documents: SpanDocumentRow[];
  artifactRefs: ArtifactRefRow[];
  artifactPairs: ArtifactPairRow[];
  chunks: SpanChunkRow[];
  links: SpanLinkValues[];
  events: SpanEventValues[];
}

/** What `normalizeSpan` reads: one span event with its resource and scope. */
export interface SpanInput {
  span: SpanPayload;
  resource: ResourcePayload;
  scope: ScopePayload;
}

/** OTLP span kind as the name stored in `span.kind`. */
export function spanKindName(kind: number): string {
  return (
    ["unspecified", "internal", "server", "client", "producer", "consumer"][
      kind
    ] ?? "unspecified"
  );
}

/** Latest year Postgres reads from an ISO string with a four digit year. */
const MAX_MICROS = 253_402_300_800_000_000n;

/**
 * An OTLP nanosecond timestamp as RFC 3339 UTC text with microseconds (a JS `Date` keeps only
 * milliseconds). Null when it is not a number, is below 1 ms since the epoch (the span did not say)
 * or is past year 9999.
 */
export function timestampOf(nano: string): string | null {
  if (!/^\d+$/.test(nano)) return null;
  const value = BigInt(nano);
  return value < 1_000_000n || value / 1_000n >= MAX_MICROS
    ? null
    : nanoToTimestamp(nano);
}

/** An attribute list as a JSON object (the first value of a key wins); null when it is empty. */
function attributesJson(list: readonly PayloadKeyValue[]): JsonValue | null {
  const attributes = new Attributes(list);
  const entries = [...attributes.keys()].flatMap((key) => {
    const value = attributes.json(key);
    return value === undefined ? [] : [[key, value] as const];
  });
  return entries.length === 0 ? null : Object.fromEntries(entries);
}

/** The links of the span, as the ledger keeps them. */
const linkRows = (span: SpanPayload): SpanLinkValues[] =>
  span.links.map((l, position) => ({
    position,
    linkedTraceId: l.traceId,
    linkedSpanId: l.spanId,
    traceState: nonEmpty(l.traceState) ?? null,
    attributes: attributesJson(l.attributes),
  }));

/** The events of the span, as the ledger keeps them (content attributes are not there). */
const eventRows = (span: SpanPayload): SpanEventValues[] =>
  span.events.map((e, position) => {
    const attributes = new Attributes(e.attributes);
    return {
      position,
      name: e.name,
      time: timestampOf(e.timeUnixNano),
      exceptionType: orNull(nonEmpty(attributes.string("exception.type"))),
      exceptionMessage: orNull(
        nonEmpty(attributes.string("exception.message")),
      ),
      attributes: attributesJson(e.attributes),
    };
  });

/**
 * Normalizes one span: the compatibility step (`toCanonical`: public attributes to `ctxflow.*`), then the one
 * unpacker of `ctxflow.*` into the columns and the child rows. Pure and per span: what needs other spans (the
 * turn, the step a span is in, the conversation it inherits) is read from the columns, with `labelTrace`.
 * The links and events come from the ledger as they are.
 */
export function normalizeSpan(input: SpanInput): NormalizedSpan {
  const attributes = new Attributes(input.span.attributes);
  const resource = new Attributes(input.resource.attributes);
  const canonical = toCanonical(attributes, resource, input.scope.name);
  const { columns, ...lists } = unpack(canonical, {
    traceId: input.span.traceId,
    spanId: input.span.spanId,
    kind: input.span.kind,
    statusCode: input.span.status.code,
    serviceName: nonEmpty(resource.string("service.name")),
  });
  return {
    columns,
    ...lists,
    links: linkRows(input.span),
    events: eventRows(input.span),
  };
}
