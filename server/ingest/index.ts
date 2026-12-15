/**
 * OTLP trace ingestion: decode (protobuf or JSON), content split, semconv validation,
 * canonical ledger spans. Unknown `ctxflow.*` keys and attributes over a limit are left out and
 * counted (`limits.ts`). Pure functions; the HTTP route and the ledger call them.
 */
import validateAttributes from "../semconv/attributes.validator.generated.mjs";
import type { JsonValue, LedgerBatch } from "../ledger";
import {
  Rejection,
  TooLarge,
  assertNoContent,
  MAX_SPANS,
  getIngestLimits,
  assertRawCounts,
  assertStorable,
  attributesToJson,
  attributesToPayload,
  splitContent,
  withoutGated,
  type AttributeCounter,
} from "./attributes";
import { derivedHashes } from "./text-hash";
import { derivedUrlParts, redactUrlAttributes } from "./url-parts";
import { emptyTally, type IgnoredTally } from "./ignored";
import {
  RESOURCE_IGNORED_KEYS,
  capCount,
  trimKeys,
  trimValues,
  type Trimmed,
} from "./limits";
import {
  MAX_TEXT_ROWS_PER_REQUEST,
  STATUS_MESSAGE_KEY,
  draftTexts,
  type RawText,
  type SpanTexts,
  type TextDraft,
} from "./text";
import { decodeTraceRequestProto } from "./otlp-proto";
import { assertElementBudget } from "./prescan";
import {
  traceRequestSchema,
  type KeyValue,
  type OtlpSpan,
  type TraceRequest,
} from "./otlp-schema";

export {
  Rejection,
  TooLarge,
  getIngestLimits,
  parseIngestLimits,
} from "./attributes";
export { encodeRpcStatusProto, encodeTraceResponseProto } from "./otlp-proto";

export type WireFormat = "protobuf" | "json";

/** Decodes a request body into the typed OTLP model. Throws {@link Rejection} when malformed. */
export function decodeTraceRequest(
  body: Uint8Array,
  format: WireFormat,
): TraceRequest {
  try {
    // Before any object is built: the body size cap alone does not bound what a body decodes to.
    assertElementBudget(body, format);
    const raw: unknown =
      format === "protobuf"
        ? decodeTraceRequestProto(body)
        : JSON.parse(Buffer.from(body).toString("utf8"));
    assertRawCounts(raw);
    const parsed = traceRequestSchema.safeParse(raw);
    if (parsed.success) return parsed.data;
    const issue = parsed.error.issues[0];
    const where = issue ? ` at ${issue.path.join(".")}` : "";
    throw new Rejection(`invalid ExportTraceServiceRequest${where}`);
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

/**
 * The drops of a list around `check` (the content check, or the text split that takes content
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
  dropKeys?: ReadonlySet<string>,
): Trimmed {
  const keys = trimKeys(list, tally, dropKeys);
  attributesToPayload(keys.kept);
  validateList(where, keys.kept);
  const checked = check(keys.kept);
  const count = capCount(checked, tally);
  const values = trimValues(count.kept, tally);
  return {
    kept: values.kept,
    dropped: keys.dropped + count.dropped + values.dropped,
  };
}

/** A list where content always rejects the request (resource and scope: shared by many spans). */
function checkAttributes(
  where: string,
  list: readonly KeyValue[],
  counter: AttributeCounter,
  tally: IgnoredTally,
  dropKeys?: ReadonlySet<string>,
): Trimmed {
  return trimmed(
    where,
    list,
    tally,
    (kept) => {
      assertNoContent(kept, counter);
      return kept;
    },
    dropKeys,
  );
}

/**
 * The attributes the ledger keeps: content goes to `content` (`location` and `position` say where
 * it sat) and is left out of the span.
 */
function keptAttributes(
  where: string,
  list: readonly KeyValue[],
  counter: AttributeCounter,
  tally: IgnoredTally,
  content: RawText[],
  location: RawText["location"],
  position: number,
): Trimmed {
  const split: KeyValue[] = [];
  const result = trimmed(where, list, tally, (kept) => {
    const parts = splitContent(kept, counter);
    for (const attribute of parts.content) {
      // The stored text never holds a URL secret (query, fragment, userinfo).
      for (const safe of redactUrlAttributes([attribute], tally)) {
        content.push({ location, position, attribute: safe });
      }
    }
    split.push(...parts.content);
    return redactUrlAttributes(parts.kept, tally);
  });
  // Hashes and URL parts of what was taken off, added after the caps: they are the core's, not the producer's.
  if (location === "span") {
    result.kept.push(
      ...derivedHashes(split),
      ...derivedUrlParts(split, result.kept),
    );
  }
  return result;
}

function validId(id: string, bytes: number): boolean {
  return id.length === bytes * 2 && /^[0-9a-f]+$/.test(id) && !/^0+$/.test(id);
}

/**
 * Attribute lists of a span as the ledger keeps them (content taken off), with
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
  const limits = getIngestLimits();
  for (const resource of request.resourceSpans) {
    for (const scope of resource.scopeSpans) {
      spans += scope.spans.length;
      for (const span of scope.spans) {
        events += span.events.length;
        links += span.links.length;
      }
      if (spans > MAX_SPANS) throw new TooLarge("too many spans");
      if (events > limits.maxEvents) throw new TooLarge("too many span events");
      if (links > limits.maxLinks) throw new TooLarge("too many span links");
    }
  }
}

/** The attributes of a list without the `gated` keys. */
function gate(list: Trimmed): Trimmed {
  return { kept: withoutGated(list.kept), dropped: list.dropped };
}

/** What the ledger keeps of a list: `gated` keys only when the project stores text. */
function keptOf(list: Trimmed, storeText: boolean): KeyValue[] {
  return storeText ? list.kept : withoutGated(list.kept);
}

/**
 * The attribute lists of a span as the ledger keeps them and the content taken off them (span,
 * events, links, then the status message).
 */
function splitSpan(
  span: OtlpSpan,
  where: string,
  counter: AttributeCounter,
  tally: IgnoredTally,
  storeText: boolean,
): { kept: KeptLists; content: RawText[] } {
  const content: RawText[] = [];
  const kept: KeptLists = {
    span: keptAttributes(
      where,
      span.attributes,
      counter,
      tally,
      content,
      "span",
      0,
    ),
    events: span.events.map((e, i) =>
      keptAttributes(
        `${where} event ${i}`,
        e.attributes,
        counter,
        tally,
        content,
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
        content,
        "link",
        i,
      ),
    ),
    statusMessage: "",
  };
  if (!storeText) {
    // `gated` keys (titles) are not content, but without text storage they never reach the ledger.
    kept.span = gate(kept.span);
    kept.events = kept.events.map(gate);
    kept.links = kept.links.map(gate);
  }
  if (span.status.message !== "") {
    content.push({
      location: "status",
      position: 0,
      attribute: {
        key: STATUS_MESSAGE_KEY,
        value: { stringValue: span.status.message },
      },
    });
  }
  return { kept, content };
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

/** What one request appends: the ledger batch and the texts stored apart. */
export interface IngestBatch {
  batch: LedgerBatch;
  /** Texts per span; empty without text storage. */
  texts: SpanTexts[];
  /** The attributes left out (unknown `ctxflow.*` keys, over a limit). */
  ignored: IgnoredTally;
}

/**
 * Checks the whole request and returns what to append, or throws {@link Rejection} (400) or
 * {@link TooLarge} (413). The content of spans, events and links and the status message are taken
 * off the span; with `storeText` they are returned as `texts`, without it they are
 * dropped and the span is accepted all the same. Content in a resource or scope is rejected
 * (they are shared by many spans and stored once). A known attribute with an invalid value, a bad
 * id or timestamp, or an unstorable string reject everything, so nothing is written. Unknown
 * `ctxflow.*` keys and keys over the length limit are left out first; every other attribute is
 * checked, then the ledger keeps at most the count and value limits. What is left out is counted
 * in `ignored` and never stored.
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
  const counter: AttributeCounter = { count: 0 };
  const ignored = emptyTally();
  for (const resource of request.resourceSpans) {
    const attributes = checkAttributes(
      "resource",
      resource.resource.attributes,
      counter,
      ignored,
      RESOURCE_IGNORED_KEYS,
    );
    const resourcePayload: JsonValue = {
      attributes: attributesToPayload(keptOf(attributes, options.storeText)),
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
        attributes: attributesToPayload(
          keptOf(scopeAttributes, options.storeText),
        ),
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
        if (options.storeText && content.length > 0) {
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
    ignored,
  };
}
