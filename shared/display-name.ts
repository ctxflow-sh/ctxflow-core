import { formatDateTime, formatDay } from "./format-time";
import type { ConversationTopics } from "./agent-read";
import { NO_VERSION } from "./version-key";

/**
 * The one place that composes the visible name of a conversation, document, chunk, record or version
 * (5.1 spec, section 7). Pure and total: no data access, no clock, never throws, never returns an
 * empty label, and never a uuid, a key or a hash. It runs in the view; the read API only carries
 * the raw facts below.
 */

export interface DisplayName {
  /** Never empty. */
  label: string;
  /** `sdk`: a title the instrumentation declared; `derived`: composed from the facts. */
  origin: "sdk" | "derived";
}

/** Facts of a conversation. `sdkTitle` is `ConversationSummary.title`. */
interface ConversationEntity {
  kind: "conversation";
  sdkTitle: string | null;
  topics: ConversationTopics;
  /** ISO 8601 first time the conversation was seen. */
  startedAt: string;
}

/** Facts of a document. `sdkTitle` is the document's `sourceTitle`. */
interface DocumentEntity {
  kind: "document";
  sdkTitle: string | null;
  /** The C1 `source_id`; null when the retriever declared none. */
  sourceId: string | null;
}

/** Facts of a chunk. `sdkTitle` is the `sourceTitle` of its document. */
interface ChunkEntity {
  kind: "chunk";
  sdkTitle: string | null;
  sourceId: string | null;
  /** `ContextItemView.chunkOrdinal`. */
  chunkOrdinal: number | null;
}

/**
 * Facts of a record read by a tool. `sdkTitle` is the declared `source_title` of the record,
 * `sourceId` its C1 `source_id` (`<dataSource>/<id>`) and `dataSource` the declared
 * `ctxflow.data.source`, which may itself contain `/` (`GET /customers/{id}`).
 */
interface RecordEntity {
  kind: "record";
  sdkTitle: string | null;
  sourceId: string | null;
  dataSource: string | null;
}

/** Facts of a version (no title: the SDK defines no version attribute). */
interface VersionEntity {
  kind: "version";
  /** The declared `ctxflow.source_version` as received; null when none. */
  declared: string | null;
  /** `VersionFacts.versionOrdinal`; null when the version is not in the series. */
  versionOrdinal: number | null;
  /**
   * The series of the source was looked up (an environment was known). False: nobody looked, so
   * the raw value is shown and nothing is said about the ingestion.
   */
  searched: boolean;
  /** `VersionFacts.firstSeenAt` (ISO 8601). */
  firstSeenAt: string | null;
}

export type DisplayEntity =
  | ConversationEntity
  | DocumentEntity
  | ChunkEntity
  | RecordEntity
  | VersionEntity;

const UNKNOWN_DOCUMENT = "Unknown document";
const UNKNOWN_RECORD = "Unknown record";

/** `title` when it has text after `trim`. */
function declared(title: string | null): string | null {
  const t = title?.trim() ?? "";
  return t === "" ? null : t;
}

/** `a`, `a, b` or `a, b +N` for the names shown out of `total`. */
function listOf(names: readonly string[], total: number): string {
  const head = names.join(", ");
  const more = total - names.length;
  return more > 0 ? `${head} +${more}` : head;
}

/** A parseable ISO 8601 time, else null (the formatters throw on an invalid date). */
function validTime(iso: string | null): string | null {
  return iso !== null && !Number.isNaN(new Date(iso).getTime()) ? iso : null;
}

/** A version the reader understands as is: `v3`, `12`, `2.1.0`; not a hash or a timestamp (D6). */
const READABLE_VERSION = /^v?\d{1,5}(\.\d{1,5}){0,3}$/;

/** A served value the ingestion never read has no number; the raw value stays in the tooltip and the detail (D10). */
const NOT_READ = "version not read by the ingestion";

function documentLabel(sdkTitle: string | null, sourceId: string | null) {
  const title = declared(sdkTitle);
  if (title !== null) return { label: title, origin: "sdk" } as const;
  return {
    label: declared(sourceId) ?? UNKNOWN_DOCUMENT,
    origin: "derived",
  } as const;
}

function conversationName(e: ConversationEntity): DisplayName {
  const title = declared(e.sdkTitle);
  if (title !== null) return { label: title, origin: "sdk" };
  const { documents, documentCount, tools, toolCount } = e.topics;
  const docs = documents.map((d) => d.trim()).filter((d) => d !== "");
  if (docs.length > 0) {
    return {
      label: listOf(docs, Math.max(documentCount, docs.length)),
      origin: "derived",
    };
  }
  const names = tools.map((t) => t.trim()).filter((t) => t !== "");
  if (names.length > 0) {
    return {
      label: listOf(names, Math.max(toolCount, names.length)),
      origin: "derived",
    };
  }
  const started = validTime(e.startedAt);
  return {
    label:
      started === null
        ? "Conversation"
        : `Conversation · ${formatDateTime(started)}`,
    origin: "derived",
  };
}

/** The parts of a chunk name: the document, the chunk number (null with none) and both joined. */
export function chunkParts(entity: Extract<DisplayEntity, { kind: "chunk" }>): {
  document: string;
  chunk: string | null;
  label: string;
  origin: DisplayName["origin"];
} {
  const doc = documentLabel(entity.sdkTitle, entity.sourceId);
  const chunk =
    entity.chunkOrdinal === null ? null : `chunk ${entity.chunkOrdinal}`;
  return {
    document: doc.label,
    chunk,
    label: chunk === null ? doc.label : `${doc.label} · ${chunk}`,
    origin: doc.origin,
  };
}

function chunkName(e: ChunkEntity): DisplayName {
  const { label, origin } = chunkParts(e);
  return { label, origin };
}

/**
 * `<data.source> · <id>`. The id is `sourceId` without the exact prefix `<dataSource>/`, never a
 * split on `/` (the source may have slashes). The one place a derived name shows the identity of
 * the item (D9, 6-1): the label of a record is its source and id. A declared title wins.
 */
function recordName(e: RecordEntity): DisplayName {
  const title = declared(e.sdkTitle);
  if (title !== null) return { label: title, origin: "sdk" };
  const source = declared(e.dataSource);
  const sourceId = declared(e.sourceId);
  if (source === null)
    return { label: sourceId ?? UNKNOWN_RECORD, origin: "derived" };
  // The exact declared value: it is what the prefix of `source_id` was built from.
  const prefix = `${e.dataSource ?? ""}/`;
  const id =
    sourceId !== null && sourceId.startsWith(prefix)
      ? declared(sourceId.slice(prefix.length))
      : null;
  return {
    label: id === null ? (sourceId ?? source) : `${source} · ${id}`,
    origin: "derived",
  };
}

function versionName(e: VersionEntity): DisplayName {
  const raw = declared(e.declared);
  const value = raw === NO_VERSION ? null : raw;
  if (value !== null && READABLE_VERSION.test(value)) {
    return { label: value, origin: "derived" };
  }
  if (e.versionOrdinal === null) {
    if (value === null) return { label: "no version", origin: "derived" };
    // Looked up and absent: not read by the ingestion. Not looked up: the raw value, nothing more.
    return { label: e.searched ? NOT_READ : value, origin: "derived" };
  }
  const seen = validTime(e.firstSeenAt);
  return {
    label:
      seen === null
        ? `v${e.versionOrdinal}`
        : `v${e.versionOrdinal} · ${formatDay(seen)}`,
    origin: "derived",
  };
}

/** The visible name of `entity`: the declared title when there is one, else the derived name. */
export function displayName(entity: DisplayEntity): DisplayName {
  switch (entity.kind) {
    case "conversation":
      return conversationName(entity);
    case "document":
      return documentLabel(entity.sdkTitle, entity.sourceId);
    case "chunk":
      return chunkName(entity);
    case "record":
      return recordName(entity);
    case "version":
      return versionName(entity);
  }
}

/** The label of a turn: "Turn N" with its order in the conversation, plain "Turn" with none. Never an id. */
export function turnLabel(seq: number | null): string {
  return seq === null ? "Turn" : `Turn ${seq}`;
}
