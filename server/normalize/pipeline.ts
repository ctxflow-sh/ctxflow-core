/**
 * Index events from the pipeline (ADR-013): the chunks an instrumented ingestion writes and
 * deletes, instead of an observer polling the customer's index. One span is not enough: the write
 * is `ingest.upsert` (ids and text hashes), the C1 and C2 keys of a written chunk are on the
 * `ingest.chunk` span of its document. They are joined per trace, by chunk id. Pure.
 */
import { boundKey } from "./keys";
import type { IndexEventDraft, PipelineSpanDraft } from "./types";

interface ChunkKeys {
  sourceId?: string;
  sourceVersion?: string;
  sourceHash?: string;
  idMode?: string;
  chunkerVersion?: string;
  embedModel?: string;
  textHash?: string;
  seq: number;
}

/** Chunk keys by chunk id, from the `ingest.chunk` spans of a trace. */
function chunkKeysById(
  spans: readonly PipelineSpanDraft[],
): Map<string, ChunkKeys> {
  const keys = new Map<string, ChunkKeys>();
  for (const s of spans) {
    if (s.kind !== "chunk") continue;
    s.ids.forEach((id, i) => {
      if (id === "") return;
      const textHash = s.textHashes[i];
      keys.set(id, {
        ...c1Of(s),
        ...(textHash ? { textHash } : {}),
        seq: s.seq,
      });
    });
  }
  return keys;
}

/** The delete of a whole document: `chunkId` is empty, the store expands it to the live chunks. */
function documentDelete(s: PipelineSpanDraft): IndexEventDraft | undefined {
  if (s.sourceId === undefined) return undefined;
  return {
    indexName: boundKey(s.indexName),
    chunkId: "",
    eventId: boundKey(`pipeline:${s.traceId}:${s.spanId}:delete:`),
    op: "delete",
    level: "N1",
    observedAt: s.at,
    resync: false,
    origin: "pipeline",
    sourceId: s.sourceId,
    ...(s.sourceVersion === undefined
      ? {}
      : { sourceVersion: s.sourceVersion }),
    prov: s.prov,
  };
}

/** The event of one chunk of a write or delete span, with the keys the join found for it. */
function chunkEvent(
  s: PipelineSpanDraft,
  id: string,
  i: number,
  known: ChunkKeys | undefined,
): IndexEventDraft {
  const textHash = s.textHashes[i] || known?.textHash;
  const own = c1Of(s);
  const c1 = own.sourceId === undefined ? (known ?? {}) : own;
  const joined =
    known !== undefined && s.kind === "upsert" && known.seq !== s.seq;
  const seqs = joined ? [s.seq, known.seq].sort((a, b) => a - b) : [s.seq];
  return {
    indexName: boundKey(s.indexName),
    chunkId: boundKey(id),
    eventId: boundKey(`pipeline:${s.traceId}:${s.spanId}:${s.kind}:${id}`),
    op: s.kind === "delete" ? "delete" : "insert",
    level: textHash === undefined ? "N1" : "N2",
    observedAt: s.at,
    resync: false,
    origin: "pipeline",
    ...(textHash === undefined ? {} : { textHash }),
    ...(s.kind === "delete" ? {} : c1Keys(c1)),
    prov: { ...s.prov, evidenceSeqs: seqs },
  };
}

/**
 * Index events of the `ingest.upsert` and `ingest.delete` spans of one trace. Only the spans that
 * are new in the batch (`seq > after`) write events, plus the writes whose C1 comes from a chunk
 * span that is new (a chunk span that arrives after its write): the store enriches the row by its
 * event id. A write span that declares C1 itself keeps it. The op of a write is `insert`; the
 * store turns it into `update` when the chunk already has an event.
 */
export function pipelineIndexEvents(
  spans: readonly PipelineSpanDraft[],
  after: number,
): IndexEventDraft[] {
  const keys = chunkKeysById(spans);
  const out: IndexEventDraft[] = [];
  for (const s of spans) {
    if (s.kind === "chunk") continue;
    if (s.kind === "delete" && s.ids.every((id) => id === "")) {
      const doc = s.seq > after ? documentDelete(s) : undefined;
      if (doc !== undefined) out.push(doc);
      continue;
    }
    s.ids.forEach((id, i) => {
      if (id === "") return;
      const known = keys.get(id);
      const isNew = s.seq > after || (known !== undefined && known.seq > after);
      if (isNew) out.push(chunkEvent(s, id, i, known));
    });
  }
  return out;
}

function c1Of(s: PipelineSpanDraft): Omit<ChunkKeys, "seq" | "textHash"> {
  const out: Omit<ChunkKeys, "seq" | "textHash"> = {};
  if (s.sourceId !== undefined) out.sourceId = s.sourceId;
  if (s.sourceVersion !== undefined) out.sourceVersion = s.sourceVersion;
  if (s.sourceHash !== undefined) out.sourceHash = s.sourceHash;
  if (s.idMode !== undefined) out.idMode = s.idMode;
  if (s.chunkerVersion !== undefined) out.chunkerVersion = s.chunkerVersion;
  if (s.embedModel !== undefined) out.embedModel = s.embedModel;
  return out;
}

/** The C1 and C2 keys of a chunk, without the join bookkeeping. */
function c1Keys(k: Partial<ChunkKeys>): Omit<ChunkKeys, "seq" | "textHash"> {
  const {
    sourceId,
    sourceVersion,
    sourceHash,
    idMode,
    chunkerVersion,
    embedModel,
  } = k;
  return {
    ...(sourceId === undefined ? {} : { sourceId }),
    ...(sourceVersion === undefined ? {} : { sourceVersion }),
    ...(sourceHash === undefined ? {} : { sourceHash }),
    ...(idMode === undefined ? {} : { idMode }),
    ...(chunkerVersion === undefined ? {} : { chunkerVersion }),
    ...(embedModel === undefined ? {} : { embedModel }),
  };
}
