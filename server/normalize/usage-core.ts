/**
 * Usage computed by the core (M14b T2, decision U1): the verdict of a turn that no SDK scored.
 * When the core has the text of a turn (the project stores text) and no `ctxflow.usage` span
 * speaks for it, it scores the retrieved items against the answer with `lexical-overlap-v1`
 * (`usage-score/`), the method the SDK and the collector use, and returns the same drafts a
 * `ctxflow.usage` span would give. Pure; `usage-text.ts` reads what it needs.
 *
 * The SDK verdict wins (ADR-013). The drafts of this module cite a fixed source
 * ({@link CORE_USAGE_SPAN_REF}) that starts at the epoch, so the upsert of the store never lets
 * them replace a row read from a span, and `store.ts` removes them once a span speaks for the turn.
 */
import { USAGE_SPAN_NAME } from "../semconv/generated";
import { boundKey } from "./keys";
import { nanoToDate } from "./values";
import type {
  PayloadAnyValue,
  PayloadKeyValue,
  Provenance,
  SignalDraft,
  SpanPayload,
  UsageDraft,
} from "./types";
import { evaluate, findRoot } from "./usage-score/evaluate";
import { PARENT_IS_REMOTE_MASK, extract } from "./usage-score/extract";
import { DEFAULT_THRESHOLD, METHOD } from "./usage-score/score";

/** `source_span_ref` of the rows the core computed; no real span has this id (16 hex digits). */
export const CORE_USAGE_SPAN_REF = "ctxflow-core-usage";

/** Adapter name and version of the provenance of a core verdict; the version replays the ledger. */
const CORE_USAGE_ADAPTER = "ctxflow-core-usage";
const CORE_USAGE_VERSION = "1";

/** `name@version` in the version tag of the registry: a new version replays every chain. */
export const CORE_USAGE_TAG = `${CORE_USAGE_ADAPTER}@${CORE_USAGE_VERSION}`;

/** A span of one trace with the content the project stored for it (`span_text`, by key). */
export interface CoreUsageSpan {
  /** `evidence_event.seq` of the span. */
  seq: number;
  span: SpanPayload;
  texts: ReadonlyMap<string, string>;
}

/** What the core computed for one turn trace. */
export interface CoreUsage {
  usage: UsageDraft[];
  /** The S7 signal of the turn: usage data exists for the environment. */
  signal: SignalDraft;
}

/**
 * The turn trace a `ctxflow.usage` span names (the adapter's rule: the span's own trace when it
 * has a parent there, else the trace of its first span link), or undefined when the span is not
 * a usage span. Whatever the span says, a turn it names has a verdict from the SDK or collector.
 */
export function usageSpanTurn(span: SpanPayload): string | undefined {
  const isUsage =
    span.name === USAGE_SPAN_NAME ||
    span.attributes.some((a) => a.key.startsWith("ctxflow.usage."));
  if (!isUsage) return undefined;
  const link = span.links[0];
  return span.parentSpanId === ""
    ? (link?.traceId ?? span.traceId)
    : span.traceId;
}

/** An OTLP attribute value as the scorer reads it: an integer is a `bigint`, a list is a list. */
function nativeValue(value: PayloadAnyValue): unknown {
  if (value.stringValue !== undefined) return value.stringValue;
  if (value.boolValue !== undefined) return value.boolValue;
  if (value.intValue !== undefined) {
    try {
      return BigInt(value.intValue);
    } catch {
      return undefined;
    }
  }
  if (value.doubleValue !== undefined) return value.doubleValue;
  if (value.arrayValue !== undefined) {
    return value.arrayValue.values.map(nativeValue);
  }
  if (value.kvlistValue !== undefined)
    return nativeAttributes(value.kvlistValue.values);
  return undefined;
}

/** Attributes by key, the first occurrence of a key winning, as the ledger readers do. */
function nativeAttributes(
  list: readonly PayloadKeyValue[],
): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const { key, value } of list) {
    if (!(key in out)) out[key] = nativeValue(value);
  }
  return out;
}

/**
 * The verdict of the turn of `traceId` from its spans and their stored text; undefined when the
 * text gives no answer (the project does not store text, or the answer was not sent): the turn
 * then keeps no verdict, as before. `truncated`: some text was cut or left out, so the turn is
 * incomplete.
 */
export function coreUsage(
  traceId: string,
  spans: readonly CoreUsageSpan[],
  truncated: boolean,
): CoreUsage | undefined {
  const bySpanId = new Map(spans.map((s) => [s.span.spanId, s]));
  const records = spans.map(({ span, texts }) =>
    extract({
      spanId: span.spanId,
      parentId: span.parentSpanId,
      endNs: BigInt(span.endTimeUnixNano),
      name: span.name,
      remoteParent: (span.flags & PARENT_IS_REMOTE_MASK) !== 0,
      attrs: {
        ...nativeAttributes(span.attributes),
        ...Object.fromEntries(texts),
      },
    }),
  );
  const result = evaluate(
    traceId,
    records,
    findRoot(records),
    DEFAULT_THRESHOLD,
    truncated,
  );
  // Nothing scored (no item has text): no verdict, the turn stays as it is.
  if (result === undefined || result.items.length === 0) return undefined;

  // Evidence: the turn's anchor and every span that gave the answer or an item.
  const evidence = new Set<number>();
  const anchor = bySpanId.get(result.anchor.spanId);
  if (anchor !== undefined) evidence.add(anchor.seq);
  for (const r of records) {
    if (r.docs.length > 0 || r.llmAnswer !== "" || r.outputValue !== "") {
      const seq = bySpanId.get(r.spanId)?.seq;
      if (seq !== undefined) evidence.add(seq);
    }
  }
  const prov: Provenance = {
    confidence: "observed",
    method: METHOD,
    adapter: CORE_USAGE_ADAPTER,
    adapterVersion: CORE_USAGE_VERSION,
    evidenceSeqs: [...evidence].sort((a, b) => a - b),
  };
  const usage = result.items.map((item): UsageDraft => ({
    traceId,
    spanRef: CORE_USAGE_SPAN_REF,
    startedAt: new Date(0),
    turnTraceId: traceId,
    turnSpanRef: result.parentSpanId,
    itemRef: boundKey(item.id),
    scoringMethod: METHOD,
    score: item.score,
    threshold: result.threshold,
    used: item.used,
    complete: result.complete,
    prov,
  }));
  const seenAt = nanoToDate(anchor?.span.startTimeUnixNano ?? "0");
  return {
    usage,
    signal: { signal: "S7", seenAt, prov },
  };
}
