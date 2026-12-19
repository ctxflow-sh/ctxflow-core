import { formatDateTime, formatDay } from "./format-time";
import { NO_VERSION } from "./version-key";

/**
 * The one place that composes the visible name of a conversation, document, chunk, record or version
 * (`displayName`). Pure and total: no data access, no clock, never throws, never returns an
 * empty label, and never a uuid, a key or a hash. It runs in the view; the read API only carries
 * the raw facts below.
 */

export interface DisplayName {
  /** Never empty. */
  label: string;
  /** `sdk`: a title the instrumentation declared; `derived`: composed from the facts. */
  origin: "sdk" | "derived";
}

/** What a conversation was about (the `topics` of a conversation summary): the names shown and the totals. */
interface ConversationTopics {
  documents: string[];
  documentCount: number;
  tools: string[];
  toolCount: number;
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
  /** The declared `source_id`; null when the retriever declared none. */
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
 * `sourceId` its declared `source_id` (`<dataSource>/<id>`) and `dataSource` the declared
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

/**
 * Facts of a pipeline run: the declared name, else the names of its steps (`stepNames` out of
 * `stepNameCount`, the `PipelineRunSummary` fields), else the start time.
 */
interface PipelineEntity {
  kind: "pipeline";
  /** `PipelineRunSummary.name`; null when the application declared none. */
  sdkName: string | null;
  stepNames: readonly string[];
  stepNameCount: number;
  /** ISO 8601 start of the run. */
  startedAt: string;
}

/** Facts of a step: its declared name, or the span name of an `ingest.*` or `data.write` step. */
interface StepEntity {
  kind: "step";
  /** `StepNode.name`. */
  name: string;
}

/**
 * Facts of an artifact that is no document, chunk or record: a kind a client declared, or a
 * plain value. `ref` is the id the client gave; for a plain `value` it is the value itself (bounded),
 * for a `value_hash` a sha256 that is never shown.
 */
interface ArtifactEntity {
  kind: "artifact";
  /** `ArtifactNode.kind`; `""` for a plain value. */
  artifactKind: string;
  ref: string;
  /** `ArtifactNode.plain`. */
  plain: "value" | "value_hash" | null;
}

export type DisplayEntity =
  | ConversationEntity
  | DocumentEntity
  | ChunkEntity
  | RecordEntity
  | VersionEntity
  | PipelineEntity
  | StepEntity
  | ArtifactEntity;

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

/** A version the reader understands as is: `v3`, `12`, `2.1.0`; not a hash or a timestamp. */
const READABLE_VERSION = /^v?\d{1,5}(\.\d{1,5}){0,3}$/;

/** A served value the ingestion never read has no number; the raw value stays in the tooltip and the detail. */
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
 * the item: the label of a record is its source and id. A declared title wins.
 */
function recordName(e: RecordEntity): DisplayName {
  const title = declared(e.sdkTitle);
  if (title !== null) return { label: title, origin: "sdk" };
  const source = declared(e.dataSource);
  const sourceId = declared(e.sourceId);
  if (source === null) return { label: UNKNOWN_RECORD, origin: "derived" };
  const prefix = `${source}/`;
  const id =
    sourceId !== null && sourceId.startsWith(prefix)
      ? declared(sourceId.slice(prefix.length))
      : null;
  return {
    label: id === null ? source : `${source} · ${id}`,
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

/** Fixed words of the steps core names itself (`ingest.*`, `data.write`); any other step shows its declared name. */
const STEP_WORDS: Readonly<Record<string, string>> = {
  "ingest.parse": "parse",
  "ingest.chunk": "chunk",
  "ingest.embed": "embed",
  "ingest.upsert": "upsert",
  "ingest.delete": "delete",
  "ingest.run": "ingest run",
  "ingest.document": "document",
  "data.write": "record write",
};

function stepName(e: StepEntity): DisplayName {
  const word = STEP_WORDS[e.name];
  if (word !== undefined) return { label: word, origin: "derived" };
  const name = declared(e.name);
  return name === null
    ? { label: "Step", origin: "derived" }
    : { label: name, origin: "sdk" };
}

function pipelineName(e: PipelineEntity): DisplayName {
  const name = declared(e.sdkName);
  if (name !== null) return { label: name, origin: "sdk" };
  const names = e.stepNames.map(
    (n) => stepName({ kind: "step", name: n }).label,
  );
  if (names.length > 0) {
    return {
      label: listOf(names, Math.max(e.stepNameCount, names.length)),
      origin: "derived",
    };
  }
  const started = validTime(e.startedAt);
  return {
    label:
      started === null
        ? "Pipeline run"
        : `Pipeline run · ${formatDateTime(started)}`,
    origin: "derived",
  };
}

/** The longest plain value shown as a name. */
const MAX_PLAIN_VALUE = 256;

function artifactName(e: ArtifactEntity): DisplayName {
  if (e.plain === "value_hash") {
    return { label: "hashed value", origin: "derived" };
  }
  const ref = declared(e.ref);
  if (e.artifactKind === "") {
    return {
      label:
        ref === null || e.plain === null
          ? "Value"
          : ref.slice(0, MAX_PLAIN_VALUE),
      origin: "derived",
    };
  }
  const kind = declared(e.artifactKind) ?? "artifact";
  return {
    label: ref === null ? kind : `${kind} ${ref}`,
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
    case "pipeline":
      return pipelineName(entity);
    case "step":
      return stepName(entity);
    case "artifact":
      return artifactName(entity);
  }
}

/** The label of a turn: "Turn N" with its order in the conversation, plain "Turn" with none. Never an id. */
export function turnLabel(seq: number | null): string {
  return seq === null ? "Turn" : `Turn ${seq}`;
}
