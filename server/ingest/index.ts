/**
 * OTLP trace ingestion (M05 T8): decode (protobuf or JSON), custody guard, semconv validation,
 * canonical ledger spans. Unknown `ctxflow.*` keys and attributes over a limit are left out and
 * counted (ADR-015, `limits.ts`). Pure functions; the HTTP route and the ledger call them.
 */
import validateAttributes from "../semconv/attributes.validator.generated.mjs";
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
  splitContent,
  type AttributeCounter,
} from "./custody";
import { emptyTally, type IgnoredTally } from "./ignored";
import { capCount, trimKeys, trimValues, type Trimmed } from "./limits";
import { CUSTODY_KEY_ID, CUSTODY_MODE } from "../semconv";
import {
  CUSTODY_KEY_ID_PATTERN,
  CUSTODY_MODES,
  type CustodyMode,
} from "../../shared/capabilities";
import {
  MAX_TEXT_ROWS_PER_REQUEST,
  STATUS_MESSAGE_KEY,
  draftTexts,
  type RawText,
  type SpanTexts,
  type TextDraft,
} from "./text";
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

/**
 * Checks the known keys of an attribute list against the semantic conventions (type and shape);
 * `where` names it in the error. Unknown `ctxflow.*` keys were left out before.
 */
function validateList(where: string, list: readonly KeyValue[]): void {
  if (validateAttributes(attributesToJson(list))) return;
  const first = validateAttributes.errors?.[0];
  throw new Rejection(
    `${where}: attribute ${(first?.instancePath ?? "").slice(0, 120)} ${first?.message ?? "is invalid"}`,
  );
}

/** A list as the ledger keeps it, and every known attribute of it that was checked (before the cap). */
interface Checked extends Trimmed {
  checked: KeyValue[];
}

/**
 * The drops of a list around `check` (the custody guard, or the text split that takes content
 * off), in this order: unknown and too long keys are left out; then every other attribute, whatever
 * its position, has its `AnyValue` structure checked (one member, int64 range, base64) and its known
 * keys validated against the semantic conventions, so an invalid known value rejects the request
 * even when it holds content; then `check`; last the count cap and the value limits on what the
 * ledger keeps.
 */
function trimmed(
  where: string,
  list: readonly KeyValue[],
  tally: IgnoredTally,
  check: (list: KeyValue[]) => KeyValue[],
): Checked {
  const keys = trimKeys(list, tally);
  attributesToPayload(keys.kept);
  validateList(where, keys.kept);
  const checked = check(keys.kept);
  const count = capCount(checked, tally);
  const values = trimValues(count.kept, tally);
  return {
    kept: values.kept,
    checked,
    dropped: keys.dropped + count.dropped + values.dropped,
  };
}

/** A list where content always rejects the request (resource, scope, or «Store text» off). */
function checkAttributes(
  where: string,
  list: readonly KeyValue[],
  counter: AttributeCounter,
  tally: IgnoredTally,
): Checked {
  return trimmed(where, list, tally, (kept) => {
    assertNoContent(kept, counter);
    return kept;
  });
}

/**
 * The attributes the ledger keeps. Without text storage, content rejects the request; with it,
 * content goes to `content` (`location` and `position` say where it sat) and is left out.
 */
function keptAttributes(
  where: string,
  list: readonly KeyValue[],
  counter: AttributeCounter,
  tally: IgnoredTally,
  content: RawText[] | null,
  location: RawText["location"],
  position: number,
): Trimmed {
  if (content === null) return checkAttributes(where, list, counter, tally);
  return trimmed(where, list, tally, (kept) => {
    const split = splitContent(kept, counter);
    for (const attribute of split.content) {
      content.push({ location, position, attribute });
    }
    return split.kept;
  });
}

function validId(id: string, bytes: number): boolean {
  return id.length === bytes * 2 && /^[0-9a-f]+$/.test(id) && !/^0+$/.test(id);
}

/**
 * Attribute lists of a span as the ledger keeps them (content taken off when text is stored), with
 * the attributes left out of each one (added to its `droppedAttributesCount`).
 */
interface KeptLists {
  span: Trimmed;
  events: Trimmed[];
  links: Trimmed[];
  statusMessage: string;
}

function spanBody(span: OtlpSpan, where: string, kept: KeptLists): JsonValue {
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
    attributes: attributesToPayload(kept.span.kept),
    droppedAttributesCount: span.droppedAttributesCount + kept.span.dropped,
    events: span.events.map((e, i) => ({
      timeUnixNano: e.timeUnixNano,
      name: e.name,
      attributes: attributesToPayload(kept.events[i]?.kept ?? []),
      droppedAttributesCount:
        e.droppedAttributesCount + (kept.events[i]?.dropped ?? 0),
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
        attributes: attributesToPayload(kept.links[i]?.kept ?? []),
        droppedAttributesCount:
          l.droppedAttributesCount + (kept.links[i]?.dropped ?? 0),
        flags: l.flags,
      };
    }),
    droppedLinksCount: span.droppedLinksCount,
    status: { code: span.status.code, message: kept.statusMessage },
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
 * The attribute lists of a span as the ledger keeps them and, with `storeText`, the content taken
 * off them (span, events, links, then the status message). Without it, content rejects the
 * request in that same order (the custody guard).
 */
function splitSpan(
  span: OtlpSpan,
  where: string,
  counter: AttributeCounter,
  tally: IgnoredTally,
  storeText: boolean,
): { kept: KeptLists; content: RawText[] } {
  const sink: RawText[] | null = storeText ? [] : null;
  const kept: KeptLists = {
    span: keptAttributes(
      where,
      span.attributes,
      counter,
      tally,
      sink,
      "span",
      0,
    ),
    events: span.events.map((e, i) =>
      keptAttributes(
        `${where} event ${i}`,
        e.attributes,
        counter,
        tally,
        sink,
        "event",
        i,
      ),
    ),
    links: span.links.map((l, i) =>
      keptAttributes(
        `${where} link ${i}`,
        l.attributes,
        counter,
        tally,
        sink,
        "link",
        i,
      ),
    ),
    statusMessage: "",
  };
  if (span.status.message !== "") {
    if (sink === null) {
      throw new Rejection(
        `${where}: status message is content and is not accepted`,
      );
    }
    sink.push({
      location: "status",
      position: 0,
      attribute: {
        key: STATUS_MESSAGE_KEY,
        value: { stringValue: span.status.message },
      },
    });
  }
  return { kept, content: sink ?? [] };
}

/** The texts of a span under the caps; a text the database cannot store rejects the request. */
function storableDrafts(
  content: readonly RawText[],
  budget: { rows: number },
): TextDraft[] {
  const drafts = draftTexts(content, budget);
  for (const d of drafts) {
    assertStorable(d.key);
    d.omittedKeys?.forEach(assertStorable);
    if (d.value !== null) assertStorable(d.value);
  }
  return drafts;
}

/** Start of a span from its `startTimeUnixNano`; null when it is 0. */
function startOf(span: OtlpSpan): Date | null {
  const ms = Number(BigInt(span.startTimeUnixNano) / BigInt(1_000_000));
  return ms > 0 ? new Date(ms) : null;
}

/** What one request appends: the ledger batch, the texts stored apart and the declared custody mode. */
export interface IngestBatch {
  batch: LedgerBatch;
  /** Texts per span; empty without text storage. */
  texts: SpanTexts[];
  /** The custody mode of the last resource that declares one; null when none does. */
  custodyMode: CustodyMode | null;
  /** The distinct key ids the resources declare (at most {@link MAX_KEY_IDS_PER_REQUEST}). */
  custodyKeyIds: string[];
  /** The attributes left out (unknown `ctxflow.*` keys, over a limit), ADR-015. */
  ignored: IgnoredTally;
}

function custodyModeOf(list: readonly KeyValue[]): CustodyMode | null {
  const value = list.find((a) => a.key === CUSTODY_MODE)?.value?.stringValue;
  return CUSTODY_MODES.find((m) => m === value) ?? null;
}

/** Key ids kept per request: more is not a real deployment, and each one is a write. */
const MAX_KEY_IDS_PER_REQUEST = 8;

/** The key id a resource declares; null when absent or not 8 lowercase hex (ignored, never stored). */
function custodyKeyIdOf(list: readonly KeyValue[]): string | null {
  const value = list.find((a) => a.key === CUSTODY_KEY_ID)?.value?.stringValue;
  return value !== undefined && CUSTODY_KEY_ID_PATTERN.test(value)
    ? value
    : null;
}

/** Adds the key id a resource declares to `keyIds`, up to {@link MAX_KEY_IDS_PER_REQUEST}. */
function addKeyId(keyIds: Set<string>, list: readonly KeyValue[]): void {
  const keyId = custodyKeyIdOf(list);
  if (keyId !== null && keyIds.size < MAX_KEY_IDS_PER_REQUEST)
    keyIds.add(keyId);
}

/**
 * Checks the whole request and returns what to append, or throws {@link Rejection} (400) or
 * {@link TooLarge} (413). Without `storeText`, any content key at any depth of any attribute
 * (span, events, links, resource, scope), a disallowed `filter` value or a non-empty status
 * message rejects everything (the custody guard of ADR-006). With `storeText` (ADR-014), the
 * content of spans, events and links and the status message are taken off the span and returned
 * as `texts`; content in a resource or scope is still rejected (they are shared by many spans and
 * stored once). In both modes, a known attribute with an invalid value, a bad id or timestamp, or an
 * unstorable string reject everything, so nothing is written. Unknown `ctxflow.*` keys and keys
 * over the length limit are left out first; every other attribute is checked, then the ledger
 * keeps at most the count and value limits. What is left out is counted in `ignored` and never
 * stored (ADR-015).
 * Counts (spans, events, links) are capped first. Equal resources and scopes are deduplicated by the ledger (by content hash).
 */
export function toLedgerBatch(
  request: TraceRequest,
  options: { storeText: boolean },
): IngestBatch {
  assertCounts(request);
  const resources: JsonValue[] = [];
  const scopes: JsonValue[] = [];
  const spans: LedgerBatch["spans"][number][] = [];
  const texts: SpanTexts[] = [];
  const rowBudget = { rows: MAX_TEXT_ROWS_PER_REQUEST };
  let custodyMode: CustodyMode | null = null;
  const keyIds = new Set<string>();
  const counter: AttributeCounter = { count: 0 };
  const ignored = emptyTally();
  for (const resource of request.resourceSpans) {
    const attributes = checkAttributes(
      "resource",
      resource.resource.attributes,
      counter,
      ignored,
    );
    // Read from every checked attribute: the count cap never hides a declaration.
    custodyMode = custodyModeOf(attributes.checked) ?? custodyMode;
    addKeyId(keyIds, attributes.checked);
    const resourcePayload: JsonValue = {
      attributes: attributesToPayload(attributes.kept),
      droppedAttributesCount:
        resource.resource.droppedAttributesCount + attributes.dropped,
      schemaUrl: resource.schemaUrl,
    };
    resources.push(resourcePayload);
    const resourceRef = resources.length - 1;
    for (const scope of resource.scopeSpans) {
      const scopeAttributes = checkAttributes(
        "scope",
        scope.scope.attributes,
        counter,
        ignored,
      );
      const scopePayload: JsonValue = {
        name: scope.scope.name,
        version: scope.scope.version,
        attributes: attributesToPayload(scopeAttributes.kept),
        droppedAttributesCount:
          scope.scope.droppedAttributesCount + scopeAttributes.dropped,
        schemaUrl: scope.schemaUrl,
      };
      scopes.push(scopePayload);
      const scopeRef = scopes.length - 1;
      for (const span of scope.spans) {
        const where = `span ${spans.length}`;
        if (spans.length >= MAX_SPANS) throw new TooLarge("too many spans");
        const { kept, content } = splitSpan(
          span,
          where,
          counter,
          ignored,
          options.storeText,
        );
        const body = spanBody(span, where, kept);
        assertStorable(body);
        spans.push({
          resource: resourceRef,
          scope: scopeRef,
          span: body,
        });
        if (content.length > 0) {
          texts.push({
            span: spans.length - 1,
            traceId: span.traceId.toLowerCase(),
            spanId: span.spanId.toLowerCase(),
            startedAt: startOf(span),
            texts: storableDrafts(content, rowBudget),
          });
        }
      }
    }
  }
  resources.forEach(assertStorable);
  scopes.forEach(assertStorable);
  return {
    batch: { resources, scopes, spans },
    texts,
    custodyMode,
    custodyKeyIds: [...keyIds],
    ignored,
  };
}
