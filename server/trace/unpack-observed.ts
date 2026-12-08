/**
 * The `obs_*` columns: an observer event the span reports (`ctxflow.observe.index` or `ctxflow.observe.source`
 * present), and the data source and kind of the records a span writes. Observer spans are deprecated (no producer
 * since the edge observers were retired); they stay readable for data from earlier builds.
 *
 * An observer span that misses an attribute the event cannot do without, or has an invalid one, gives no event:
 * the span keeps its other columns and the failure is counted (names only, never a value).
 */
import type { span } from "../db/schema";
import { boundKey } from "../normalize/keys";
import { count } from "../normalize/metrics";
import type { Attributes } from "../normalize/types";
import { nonEmpty } from "../normalize/values";
import {
  CHUNKER_VERSION,
  EMBED_MODEL,
  ID_MODE,
  OBSERVE_CHUNK_ID,
  OBSERVE_CONFIG_VERSION,
  OBSERVE_ETAG,
  OBSERVE_EVENT_ID,
  OBSERVE_INDEX,
  OBSERVE_LAST_MODIFIED,
  OBSERVE_LEVEL,
  OBSERVE_OBSERVED_AT,
  OBSERVE_OP,
  OBSERVE_POLL_INTERVAL_S,
  OBSERVE_RESYNC,
  OBSERVE_SINCE,
  OBSERVE_SIZE,
  OBSERVE_SOURCE,
  OBSERVE_TEXT_HASH,
  OBSERVE_VERSION,
  SOURCE_HASH,
  SOURCE_ID,
  SOURCE_VERSION,
} from "../semconv/generated";

/** The `obs_*` columns of `span`. */
export type ObservedColumns = Required<
  Pick<
    typeof span.$inferInsert,
    Extract<keyof typeof span.$inferInsert, `obs${string}`>
  >
>;

/** An attribute of an observer span is missing or invalid. */
class Malformed extends Error {}

/** Calendar date and time with an explicit offset (`Z` or `+hh:mm`), as the edge writes them. */
const RFC3339 =
  /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})$/;

/** An RFC 3339 attribute as the text Postgres reads; undefined when absent; throws when present and invalid. */
function timestampOf(a: Attributes, key: string): string | undefined {
  const value = nonEmpty(a.string(key));
  if (value === undefined) return undefined;
  if (!RFC3339.test(value) || Number.isNaN(new Date(value).getTime())) {
    throw new Malformed();
  }
  return value;
}

function required(a: Attributes, key: string): string {
  const value = nonEmpty(a.string(key));
  if (value === undefined) throw new Malformed();
  return value;
}

function oneOf(a: Attributes, key: string, allowed: readonly string[]): string {
  const value = required(a, key);
  if (!allowed.includes(value)) throw new Malformed();
  return value;
}

/** A number attribute that must pass `valid`; undefined when absent, throws when present and not valid. */
function numberOf(
  a: Attributes,
  key: string,
  valid: (n: number) => boolean,
): number | undefined {
  if (!a.has(key)) return undefined;
  const n = a.number(key);
  if (n === undefined || !valid(n)) throw new Malformed();
  return n;
}

const orNull = <T>(value: T | undefined): T | null => value ?? null;
const text = (a: Attributes, key: string): string | null =>
  orNull(nonEmpty(a.string(key)));

export const NO_OBSERVED: ObservedColumns = {
  obsKind: null,
  obsOp: null,
  obsLevel: null,
  obsEventId: null,
  obsObservedAt: null,
  obsSince: null,
  obsPollIntervalS: null,
  obsConfigVersion: null,
  obsResync: null,
  obsVersion: null,
  obsIndexName: null,
  obsChunkId: null,
  obsTextHash: null,
  obsSourceName: null,
  obsSourceId: null,
  obsSourceVersion: null,
  obsSourceHash: null,
  obsSourceKind: null,
  obsEtag: null,
  obsLastModified: null,
  obsSize: null,
  obsIdMode: null,
  obsChunkerVersion: null,
  obsEmbedModel: null,
  obsDataSource: null,
};

/** The fields every observer event has. */
function common(a: Attributes): Partial<ObservedColumns> {
  const observedAt = timestampOf(a, OBSERVE_OBSERVED_AT);
  if (observedAt === undefined) throw new Malformed();
  return {
    obsOp: oneOf(a, OBSERVE_OP, ["insert", "update", "delete"]),
    obsLevel: oneOf(a, OBSERVE_LEVEL, ["N1", "N2"]),
    obsEventId: boundKey(required(a, OBSERVE_EVENT_ID)),
    obsObservedAt: observedAt,
    obsResync: a.bool(OBSERVE_RESYNC) === true,
    obsVersion: text(a, OBSERVE_VERSION),
    obsSince: orNull(timestampOf(a, OBSERVE_SINCE)),
    obsPollIntervalS: orNull(
      numberOf(a, OBSERVE_POLL_INTERVAL_S, (n) => Number.isFinite(n) && n > 0),
    ),
    obsConfigVersion: text(a, OBSERVE_CONFIG_VERSION),
  };
}

function indexEvent(a: Attributes): Partial<ObservedColumns> {
  const sourceId = nonEmpty(a.string(SOURCE_ID));
  return {
    ...common(a),
    obsKind: "index_event",
    obsIndexName: boundKey(required(a, OBSERVE_INDEX)),
    obsChunkId: boundKey(required(a, OBSERVE_CHUNK_ID)),
    obsTextHash: text(a, OBSERVE_TEXT_HASH),
    obsSourceId: sourceId === undefined ? null : boundKey(sourceId),
    obsSourceVersion: text(a, SOURCE_VERSION),
    obsSourceHash: text(a, SOURCE_HASH),
    obsIdMode: text(a, ID_MODE),
    obsChunkerVersion: text(a, CHUNKER_VERSION),
    obsEmbedModel: text(a, EMBED_MODEL),
  };
}

function sourceEvent(a: Attributes): Partial<ObservedColumns> {
  return {
    ...common(a),
    obsKind: "source_event",
    obsSourceName: boundKey(required(a, OBSERVE_SOURCE)),
    obsSourceId: boundKey(required(a, SOURCE_ID)),
    obsSourceKind: "document",
    obsSourceHash: text(a, SOURCE_HASH),
    obsEtag: text(a, OBSERVE_ETAG),
    obsLastModified: orNull(timestampOf(a, OBSERVE_LAST_MODIFIED)),
    obsSize: orNull(
      numberOf(a, OBSERVE_SIZE, (n) => Number.isSafeInteger(n) && n >= 0),
    ),
  };
}

/**
 * The observer columns of a span: an index event when it carries `ctxflow.observe.index`, else a source event when
 * it carries `ctxflow.observe.source`, else (a record write) only the kind. `record` is the data source of the records
 * a write span wrote, when it wrote any.
 */
export function observedColumns(
  a: Attributes,
  record: { source: string } | undefined,
  isRecordWrite: boolean,
): ObservedColumns {
  const asIndex = a.has(OBSERVE_INDEX);
  if (asIndex || a.has(OBSERVE_SOURCE)) {
    try {
      return { ...NO_OBSERVED, ...(asIndex ? indexEvent(a) : sourceEvent(a)) };
    } catch (error) {
      if (!(error instanceof Malformed)) throw error;
      count(`span_unpack_malformed_observer.${asIndex ? "index" : "source"}`);
      return NO_OBSERVED;
    }
  }
  if (!isRecordWrite) return NO_OBSERVED;
  return {
    ...NO_OBSERVED,
    obsKind: "record_write",
    obsSourceKind: record === undefined ? null : "record",
    obsDataSource: record?.source ?? null,
  };
}
